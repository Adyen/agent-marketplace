package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

func syncDeployedPlace(ctx context.Context, resolved ResolveResult, offline bool, repoRoot string) (PlaceSyncResult, error) {
	cfg := resolved.placeConfig
	if cfg == nil {
		cfg = resolved.MergedCfg
	}
	if len(resolved.placeTargets) == 0 {
		return PlaceSyncResult{Skipped: placeCollectionSkipWarnings(cfg, nil, nil)}, nil
	}
	if resolved.placeProfileReader == nil {
		return PlaceSyncResult{}, fmt.Errorf("deployed place profile reader is unavailable")
	}
	environment, err := currentPlaceApprovalEnvironment()
	if err != nil {
		return PlaceSyncResult{}, err
	}
	mode := resolver.MarketplaceResolveModeRefresh
	if offline {
		mode = resolver.MarketplaceResolveModeCachedNoFetch
	}
	reads := deployedPlacePruneReads(resolved, cfg)
	registerReads := append([]dependencytxn.ReadAssertion(nil), resolved.placeSelectionReads...)
	preapproval := resolved.deployedPlacePreapproval(targetprofile.RecordOrganizationApproval)
	return syncPlaceUpserts(ctx, cfg, resolved.placeTargets, environment, resolved.placeProfileReader,
		marketplace.NewResolver(), mode, repoRoot, reads, registerReads, preapproval,
		resolved.placeProfileSelector, resolved.placeEvidence)
}

var errPreapprovalStateRootMismatch = errors.New("organization preapproval names a different canonical state root")

// A nil recorder evaluates the same grant without publishing consent.
func (resolved *ResolveResult) deployedPlacePreapproval(record func(targetprofile.ApprovalBinding) error) placePreapproval {
	grants, reads := resolved.placePreapprovals, resolved.placeSelectionReads
	if len(grants) == 0 || len(reads) == 0 {
		return nil
	}
	return func(binding targetprofile.ApprovalBinding) error {
		var mismatch bool
		for _, grant := range grants {
			switch grant.Match(binding) {
			case config.PlacePreapprovalStateRootMismatch:
				mismatch = true
			case config.PlacePreapprovalExact:
				if err := dependencytxn.ValidateReadAssertions(reads); err != nil {
					return err
				}
				if record != nil {
					return record(binding)
				}
				return nil
			}
		}
		if mismatch {
			return errPreapprovalStateRootMismatch
		}
		return targetprofile.ErrApprovalRequired
	}
}

func deployedPlacePruneReads(resolved ResolveResult, cfg *config.Config) []dependencytxn.ReadAssertion {
	if len(resolved.placeTargets) == 0 || resolved.placeProfileReader == nil ||
		len(resolved.placeSelectionReads) == 0 || cfg == nil || len(cfg.MarketplaceExclusions) != 0 {
		return nil
	}
	return append([]dependencytxn.ReadAssertion(nil), resolved.placeSelectionReads...)
}

func currentPlaceApprovalEnvironment() (targetprofile.ApprovalEnvironment, error) {
	stateDir, err := dependencytxn.StateDir()
	if err != nil {
		return targetprofile.ApprovalEnvironment{}, fmt.Errorf("resolve state for place approval: %w", err)
	}
	return targetprofile.CurrentApprovalEnvironment(filepath.Dir(stateDir))
}

// PlaceSyncResult contains pending profiles, independently committed roots,
// ceded files, and warnings from post-commit checks.
type PlaceSyncResult struct {
	Pending              []targetprofile.Identity
	Skipped              []error
	Committed            map[string]dependencytxn.PlaceResult
	Ceded                map[string][]string
	AggregateWarnings    []error
	RequirementWarnings  []error
	VerificationWarnings []error
}

// PlaceUnmetRequirementWarning reports an unmet host-scoped prerequisite
// declared by an installed place package.
type PlaceUnmetRequirementWarning struct {
	ResourceKind    string
	ResourceName    string
	RequirementKind string
	RequirementName string
}

func (w *PlaceUnmetRequirementWarning) Error() string {
	return fmt.Sprintf("target.place.unmet-prerequisite: %s %q requires %s %q, which is not installed",
		w.ResourceKind, w.ResourceName, w.RequirementKind, w.RequirementName)
}

func (w *PlaceUnmetRequirementWarning) Remediation() string {
	return fmt.Sprintf("Install %s %q with agent-marketplace", w.RequirementKind, w.RequirementName)
}

func (w *PlaceUnmetRequirementWarning) Resource() string {
	return w.ResourceKind + "/" + w.ResourceName
}

// PlaceCheckResult separates executable changes from aggregate refusals.
// Drift includes both for callers that need an out-of-sync verdict.
type PlaceCheckResult struct {
	Pending           []targetprofile.Identity
	Skipped           []error
	Drift             []string
	Actionable        []string
	AggregateRefused  []string
	AggregateWarnings []error
}

type placeSyncGroup struct {
	identity targetprofile.Identity
	binding  targetprofile.ApprovalBinding
	profile  []byte
	packages []marketplace.ResolvedPlacePackage
}

func classifyPlaceSyncPackages(group *placeSyncGroup) (
	placePackages, registerPackages []marketplace.ResolvedPlacePackage,
	hasRegisters bool,
	err error,
) {
	profile, err := targetprofile.Parse(group.profile, group.identity)
	if err != nil {
		return nil, nil, false, err
	}
	for _, pkg := range group.packages {
		_, localKind, _ := nameutil.SplitPlaceKind(resolvedPlaceKind(pkg))
		if profile.Kinds[localKind].Deliver == "register" {
			registerPackages = append(registerPackages, pkg)
		} else {
			placePackages = append(placePackages, pkg)
		}
	}
	for _, kind := range profile.Kinds {
		hasRegisters = hasRegisters || kind.Deliver == "register"
	}
	return placePackages, registerPackages, hasRegisters, nil
}

// SyncPlaceUpserts admits exact approved profiles, resolves their locked
// packages, and commits each target root independently. A later group failure
// does not roll back earlier root commits.
func SyncPlaceUpserts(
	ctx context.Context,
	cfg *config.Config,
	enabled []string,
	environment targetprofile.ApprovalEnvironment,
	readProfile PlaceProfileReader,
	packages *marketplace.Resolver,
	mode resolver.MarketplaceResolveMode,
) (result PlaceSyncResult, retErr error) {
	return syncPlaceUpserts(ctx, cfg, enabled, environment, readProfile, packages, mode, "", nil, nil, nil, nil, config.Evidence{})
}

func syncPlaceUpserts(
	ctx context.Context,
	cfg *config.Config,
	enabled []string,
	environment targetprofile.ApprovalEnvironment,
	readProfile PlaceProfileReader,
	packages *marketplace.Resolver,
	mode resolver.MarketplaceResolveMode,
	repoRoot string,
	reads []dependencytxn.ReadAssertion,
	registerReads []dependencytxn.ReadAssertion,
	preapproval placePreapproval,
	selectProfile PlaceProfileSelector,
	evidence config.Evidence,
) (result PlaceSyncResult, retErr error) {
	slog.Debug("place sync started", "enabled_targets", len(enabled))
	defer func() {
		if retErr != nil {
			slog.Warn("place sync failed", "committed_targets", len(result.Committed), "error", retErr)
		}
	}()
	pruneDeselected := len(reads) > 0
	admission, err := preparePlaceAdmission(ctx, cfg, enabled, environment, readProfile, packages, mode,
		pruneDeselected, preapproval, selectProfile, evidence)
	if err != nil {
		return PlaceSyncResult{}, err
	}
	result = PlaceSyncResult{
		Pending:   append([]targetprofile.Identity(nil), admission.Pending...),
		Skipped:   append([]error(nil), admission.Skipped...),
		Committed: make(map[string]dependencytxn.PlaceResult),
	}

	groups, err := buildPlaceSyncGroups(admission, pruneDeselected)
	if err != nil {
		return result, err
	}
	filteredGroups := make([]*placeSyncGroup, len(groups))
	for i, group := range groups {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		placePackages, registerPackages, hasRegisters, err := classifyPlaceSyncPackages(group)
		if err != nil {
			return result, err
		}
		if hasRegisters {
			if err := syncRegisterUpserts(
				ctx, group.binding, group.profile, environment, registerPackages, pruneDeselected, registerReads,
			); err != nil {
				return result, fmt.Errorf("commit register upserts for target %s: %w", group.identity.TargetID, err)
			}
		}
		committed, ceded, err := commitPlaceChanges(
			ctx, group.binding, group.profile, environment, placePackages, pruneDeselected, true, reads...,
		)
		if err != nil {
			return result, fmt.Errorf("commit place upserts for target %s: %w", group.identity.TargetID, err)
		}
		result.Committed[group.identity.TargetID] = committed.PlaceResult
		for _, warning := range committed.Warnings {
			result.AggregateWarnings = append(result.AggregateWarnings, errors.New(warning))
		}
		if len(ceded) > 0 {
			if result.Ceded == nil {
				result.Ceded = make(map[string][]string)
			}
			result.Ceded[group.identity.TargetID] = append([]string(nil), ceded...)
		}
		filtered := *group
		filtered.packages = make([]marketplace.ResolvedPlacePackage, 0, len(placePackages))
		for _, pkg := range placePackages {
			if _, refused := committed.refused[resolvedPlacePackageID(pkg)]; !refused {
				filtered.packages = append(filtered.packages, pkg)
			}
		}
		filteredGroups[i] = &filtered
		requirementWarnings, err := placeRequirementWarnings(&filtered)
		if err != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			result.RequirementWarnings = append(result.RequirementWarnings,
				fmt.Errorf("target.place.prerequisite-evidence-unavailable: target %s: %w", group.identity.TargetID, err))
		} else {
			result.RequirementWarnings = append(result.RequirementWarnings, requirementWarnings...)
		}
	}
	if repoRoot != "" {
		result.VerificationWarnings, err = runPlaceInitialLoadChecks(ctx, filteredGroups, environment, repoRoot)
		if err != nil {
			return result, err
		}
	}
	slog.Info("place sync completed", "pending_profiles", len(result.Pending), "committed_targets", len(result.Committed))
	return result, nil
}

func placeRequirementWarnings(group *placeSyncGroup) ([]error, error) {
	if len(group.packages) == 0 {
		return nil, nil
	}
	owner, err := ownership.Open(group.binding.CanonicalRoot, ownership.WithStateRoot(group.binding.CanonicalStateRoot))
	if err != nil {
		return nil, err
	}
	snapshot, err := owner.SnapshotState()
	if err != nil {
		return nil, err
	}
	projection, err := owner.PlaceFromSnapshot(snapshot)
	if err != nil {
		return nil, err
	}
	installed := make(map[string]struct{}, len(projection.Packages))
	byID := make(map[string]ownership.PlacePackage, len(projection.Packages))
	for _, owned := range projection.Packages {
		installed[owned.Kind+"/"+owned.Name] = struct{}{}
		byID[owned.ID] = owned
	}
	var warnings []error
	for _, pkg := range group.packages {
		kind, name := resolvedPlaceKind(pkg), resolvedPlaceName(pkg)
		owned, ok := byID[resolvedPlacePackageID(pkg)]
		if !ok || owned.Binding != resolvedPlaceBinding(pkg) {
			return nil, fmt.Errorf("selected package %s/%s is missing from the committed ownership projection",
				kind, name)
		}
		for _, requirement := range owned.DeclaredRequires {
			if _, ok := installed[requirement]; ok {
				continue
			}
			separator := strings.LastIndexByte(requirement, '/')
			requirementKind, requirementName := requirement[:separator], requirement[separator+1:]
			warnings = append(warnings, &PlaceUnmetRequirementWarning{
				ResourceKind: kind, ResourceName: name,
				RequirementKind: requirementKind, RequirementName: requirementName,
			})
		}
	}
	return warnings, nil
}

func runPlaceInitialLoadChecks(
	ctx context.Context,
	groups []*placeSyncGroup,
	environment targetprofile.ApprovalEnvironment,
	repoRoot string,
) ([]error, error) {
	var warnings []error
	for _, group := range groups {
		if err := ctx.Err(); err != nil {
			return warnings, err
		}
		profile, err := targetprofile.Parse(group.profile, group.identity)
		if err != nil {
			warnings = append(warnings, fmt.Errorf("target %s initial-load profile: %w", group.identity.TargetID, err))
			continue
		}
		packages := append([]marketplace.ResolvedPlacePackage(nil), group.packages...)
		sort.SliceStable(packages, func(i, j int) bool {
			left, right := packages[i], packages[j]
			if resolvedPlaceKind(left) != resolvedPlaceKind(right) {
				return resolvedPlaceKind(left) < resolvedPlaceKind(right)
			}
			if resolvedPlaceName(left) != resolvedPlaceName(right) {
				return resolvedPlaceName(left) < resolvedPlaceName(right)
			}
			if left.Direct != nil || right.Direct != nil {
				if left.Direct != nil && right.Direct != nil && left.Direct.SourceID != right.Direct.SourceID {
					return left.Direct.SourceID < right.Direct.SourceID
				}
				return left.Direct == nil
			}
			if left.Pin.RegistryID != right.Pin.RegistryID {
				return left.Pin.RegistryID < right.Pin.RegistryID
			}
			return left.Entry.InstanceID < right.Entry.InstanceID
		})
		for _, resolved := range packages {
			if err := ctx.Err(); err != nil {
				return warnings, err
			}
			kindName, packageName := resolvedPlaceKind(resolved), resolvedPlaceName(resolved)
			targetID, localKind, scoped := nameutil.SplitPlaceKind(kindName)
			if !scoped || targetID != group.identity.TargetID {
				warnings = append(warnings, fmt.Errorf(
					"target.place.initial-load: target %s package %s has an invalid scoped kind",
					group.identity.TargetID, packageName,
				))
				continue
			}
			kind, ok := profile.Kinds[localKind]
			if !ok || kind.Verify == "" {
				continue
			}
			prepared, err := preparePlaceVerification(
				ctx, group.binding, group.profile, environment, kindName, packageName,
			)
			if err != nil {
				if ctx.Err() != nil {
					return warnings, ctx.Err()
				}
				warnings = append(warnings, fmt.Errorf(
					"target.place.initial-load: target %s package %s/%s: %w",
					group.identity.TargetID, kindName, packageName, err,
				))
				continue
			}
			expected, err := planPlaceUpsert(
				group.binding, prepared.profile, filepath.Dir(prepared.stateDir), resolved,
			)
			if err != nil {
				warnings = append(warnings, fmt.Errorf(
					"target.place.initial-load: target %s package %s/%s does not match admitted input: %w",
					group.identity.TargetID, kindName, packageName, err,
				))
				continue
			}
			if prepared.pkg.ID != expected.owner.ID ||
				prepared.pkg.Binding != expected.owner.Binding ||
				prepared.pkg.GenerationKey != expected.owner.GenerationKey {
				warnings = append(warnings, fmt.Errorf(
					"target.place.initial-load: target %s package %s/%s does not match admitted installation",
					group.identity.TargetID, kindName, packageName,
				))
				continue
			}
			if verification := prepared.pkg.Verification; verification != nil &&
				verification.Outcome == "pass" && verification.Check == prepared.checkName &&
				verification.Scope == prepared.scope {
				continue
			}
			_, err = runPreparedPlaceVerification(
				ctx, prepared, group.profile, environment, repoRoot,
				kindName, packageName, "initial-load",
			)
			if ctx.Err() != nil {
				return warnings, ctx.Err()
			}
			if err != nil {
				warnings = append(warnings, fmt.Errorf(
					"target.place.initial-load: target %s package %s/%s: %w",
					group.identity.TargetID, kindName, packageName, err,
				))
			}
		}
	}
	return warnings, nil
}

func buildPlaceSyncGroups(admission PlaceAdmission, includeEmpty bool) ([]*placeSyncGroup, error) {
	groupsByIdentity := make(map[targetprofile.Identity]*placeSyncGroup)
	if includeEmpty {
		for identity, approval := range admission.Approvals {
			profile, profileLoaded := admission.profiles[identity]
			if !profileLoaded || len(profile) == 0 || approval.Profile != identity {
				return nil, fmt.Errorf("target %s approval is missing its admitted profile", identity.TargetID)
			}
			groupsByIdentity[identity] = &placeSyncGroup{
				identity: identity, binding: approval, profile: profile,
			}
		}
	}
	for _, pkg := range admission.Packages {
		identity := resolvedPlaceBinding(pkg).ProfileIdentity
		approval, approved := admission.Approvals[identity]
		profile, profileLoaded := admission.profiles[identity]
		if !approved || !profileLoaded || len(profile) == 0 || approval.Profile != identity {
			return nil, fmt.Errorf("target %s package is missing its admitted profile or approval", identity.TargetID)
		}
		group := groupsByIdentity[identity]
		if group == nil {
			group = &placeSyncGroup{
				identity: identity, binding: approval,
				profile: profile,
			}
			groupsByIdentity[identity] = group
		}
		group.packages = append(group.packages, pkg)
	}

	groups := make([]*placeSyncGroup, 0, len(groupsByIdentity))
	for _, group := range groupsByIdentity {
		groups = append(groups, group)
	}
	// SelectedMarketplaceProfiles guarantees one exact identity per target ID.
	sort.Slice(groups, func(i, j int) bool {
		return groups[i].identity.TargetID < groups[j].identity.TargetID
	})
	for i := range groups {
		for j := i + 1; j < len(groups); j++ {
			overlap, err := placeSyncRootsOverlap(groups[i].binding.CanonicalRoot, groups[j].binding.CanonicalRoot)
			if err != nil {
				return nil, fmt.Errorf(
					"check target roots for %s and %s: %w",
					groups[i].identity.TargetID, groups[j].identity.TargetID, err,
				)
			}
			if overlap {
				return nil, fmt.Errorf(
					"target roots for %s and %s overlap",
					groups[i].identity.TargetID, groups[j].identity.TargetID,
				)
			}
		}
	}
	return groups, nil
}

// CheckDeployedPlace prepares the same deployed place inputs as sync but never
// publishes package generations or target files.
func CheckDeployedPlace(ctx context.Context, resolved ResolveResult) (result PlaceCheckResult, retErr error) {
	slog.Debug("deployed place check started", "enabled_targets", len(resolved.placeTargets))
	defer func() {
		slog.Debug("deployed place check completed",
			"pending_profiles", len(result.Pending), "drift_targets", len(result.Drift),
			"error", retErr != nil,
		)
	}()
	if len(resolved.placeTargets) == 0 {
		cfg := resolved.placeConfig
		if cfg == nil {
			cfg = resolved.MergedCfg
		}
		result.Skipped = placeCollectionSkipWarnings(cfg, resolved.placeTargets, nil)
		return result, nil
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if len(resolved.Errors) > 0 {
		return result, fmt.Errorf("resolve errors block deployed place check: %w", errors.Join(resolved.Errors...))
	}
	if resolved.placeProfileReader == nil {
		return result, fmt.Errorf("deployed place profile reader is unavailable")
	}
	environment, err := currentPlaceApprovalEnvironment()
	if err != nil {
		return result, err
	}
	cfg := resolved.placeConfig
	if cfg == nil {
		cfg = resolved.MergedCfg
	}
	if cfg == nil {
		return result, fmt.Errorf("deployed place config is unavailable")
	}
	reads := deployedPlacePruneReads(resolved, cfg)
	pruneDeselected := len(reads) > 0
	if pruneDeselected {
		if err := dependencytxn.ValidateReadAssertions(reads); err != nil {
			return result, err
		}
	}
	preapproval := resolved.deployedPlacePreapproval(nil)
	admission, err := preparePlaceAdmission(
		ctx, cfg, resolved.placeTargets, environment, resolved.placeProfileReader,
		marketplace.NewResolver(), resolver.MarketplaceResolveModeCachedNoFetch, pruneDeselected, preapproval,
		resolved.placeProfileSelector, resolved.placeEvidence,
	)
	result.Pending = append([]targetprofile.Identity(nil), admission.Pending...)
	result.Skipped = append([]error(nil), admission.Skipped...)
	if err != nil {
		return result, fmt.Errorf("prepare deployed place check: %w", err)
	}
	sort.Slice(result.Pending, func(i, j int) bool {
		return result.Pending[i].TargetID < result.Pending[j].TargetID
	})
	groups, err := buildPlaceSyncGroups(admission, pruneDeselected)
	if err != nil {
		return result, err
	}
	for _, group := range groups {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		placePackages, registerPackages, hasRegisters, err := classifyPlaceSyncPackages(group)
		if err != nil {
			return result, err
		}
		registerDrift := false
		if hasRegisters {
			registerDrift, err = checkRegisterPackages(group.binding, group.profile, registerPackages)
			if err != nil {
				return result, fmt.Errorf("check register ownership for target %s: %w", group.identity.TargetID, err)
			}
		}
		prepared, err := preparePlaceChanges(
			ctx, group.binding, group.profile, environment, placePackages, pruneDeselected, preapproval, true,
		)
		if err != nil {
			return result, fmt.Errorf("check place upserts for target %s: %w", group.identity.TargetID, err)
		}
		for _, warning := range placeAggregateWarnings(prepared.profileAggregates) {
			result.AggregateWarnings = append(result.AggregateWarnings, errors.New(warning))
		}
		actionable := registerDrift || prepared.changed
		refused := len(prepared.profileAggregates.Refused) != 0
		if actionable {
			result.Actionable = append(result.Actionable, group.identity.TargetID)
		}
		if refused {
			result.AggregateRefused = append(result.AggregateRefused, group.identity.TargetID)
		}
		if actionable || refused || len(prepared.placeRefusals) != 0 {
			result.Drift = append(result.Drift, group.identity.TargetID)
		}
	}
	if pruneDeselected {
		if err := dependencytxn.ValidateReadAssertions(reads); err != nil {
			return result, err
		}
	}
	sort.Strings(result.Drift)
	return result, nil
}

func placeSyncRootsOverlap(left, right string) (overlap bool, retErr error) {
	if placeSyncRootWithin(left, right) || placeSyncRootWithin(right, left) {
		return true, nil
	}
	leftRoot, err := openCanonicalPlaceSyncRoot(left)
	if err != nil {
		return false, fmt.Errorf("open target root %q: %w", left, err)
	}
	defer func() { retErr = errors.Join(retErr, leftRoot.Close()) }()
	rightRoot, err := openCanonicalPlaceSyncRoot(right)
	if err != nil {
		return false, fmt.Errorf("open target root %q: %w", right, err)
	}
	defer func() { retErr = errors.Join(retErr, rightRoot.Close()) }()
	leftIdentity, rightIdentity := leftRoot.Identity(), rightRoot.Identity()
	if leftIdentity.SameObject(rightIdentity) {
		return true, nil
	}
	overlap, err = placeSyncAncestorHasIdentity(right, leftIdentity)
	if err != nil || overlap {
		return overlap, err
	}
	return placeSyncAncestorHasIdentity(left, rightIdentity)
}

func openCanonicalPlaceSyncRoot(rootPath string) (*fsboundary.Dir, error) {
	return fsboundary.OpenCanonicalDir(rootPath)
}

func placeSyncAncestorHasIdentity(candidate string, identity fsboundary.Identity) (bool, error) {
	for ancestor := filepath.Dir(candidate); ancestor != candidate; {
		root, err := openCanonicalPlaceSyncRoot(ancestor)
		if err != nil {
			return false, fmt.Errorf("open target root ancestor %q: %w", ancestor, err)
		}
		matches := identity.SameObject(root.Identity())
		if err := root.Close(); err != nil {
			return false, fmt.Errorf("close target root ancestor %q: %w", ancestor, err)
		}
		if matches {
			return true, nil
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			break
		}
		ancestor = parent
	}
	return false, nil
}

func placeSyncRootWithin(parent, candidate string) bool {
	relative, err := filepath.Rel(parent, candidate)
	return err == nil && (relative == "." ||
		relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative))
}
