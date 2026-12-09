package pipeline

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

// preparedGuidedPlaceInstall carries the verified lock records, confirmed trust
// binding, and adapter enable intent into the journaled layer mutation.
type preparedGuidedPlaceInstall struct {
	records           []lockfile.MarketplaceResourceLock
	binding           targetprofile.ApprovalBinding
	profile           targetprofile.Profile
	reads             []dependencytxn.ReadAssertion
	adapterID         string
	inheritedBaseline []string
}

// IncludeGuidedPlaceInstall stages the authored include requests and adapter
// enable intent of a verified guided scoped install.
func (m *MarketplaceLayerMutation) IncludeGuidedPlaceInstall(entry config.MarketplaceEntry, place *preparedGuidedPlaceInstall) error {
	if m == nil {
		return errors.New("marketplace layer mutation is nil")
	}
	if m.editor == nil {
		return errors.New("marketplace layer mutation has no open editor")
	}
	if place == nil || len(place.records) == 0 {
		return errors.New("guided place install requires verified records")
	}
	binding, err := m.editor.EnsureMarketplaceSource(entry.URL)
	if err != nil {
		return err
	}
	if err := m.editor.IncludeMarketplacePlaceRevisions(binding, place.records); err != nil {
		return err
	}
	m.endpoint = entry
	m.endpointS = true
	m.place = place
	return nil
}

// guidedInstallLocator detects a scoped adapter resource selection: either the
// short "<target>.<kind>/<name>" form or an explicit scoped alias/browser
// locator. Ordinary names, batches, --from, and --tag keep existing handling.
func guidedInstallLocator(opts InstallOptions) (marketplace.MarketplaceLocator, bool) {
	if opts.FromURL != "" || opts.Tag != "" || opts.InstallAll {
		return marketplace.MarketplaceLocator{}, false
	}
	if opts.ExactMarketplaceLocator != nil {
		if _, _, scoped := nameutil.SplitPlaceKind(opts.ExactMarketplaceLocator.Kind); scoped {
			return *opts.ExactMarketplaceLocator, true
		}
		return marketplace.MarketplaceLocator{}, false
	}
	if len(opts.Args) != 1 {
		return marketplace.MarketplaceLocator{}, false
	}
	if loc, ok := marketplace.ParseScopedInstallShorthand(opts.Args[0]); ok {
		return loc, true
	}
	loc, err := marketplaceInstallLocator(opts)
	if err == nil {
		if _, _, scoped := nameutil.SplitPlaceKind(loc.Kind); scoped {
			return loc, true
		}
	}
	return marketplace.MarketplaceLocator{}, false
}

// installGuidedPlace performs a guided scoped adapter resource install:
// resolve and verify, prompt for trust when required, then lock, enable, and
// sync inside the ordinary journaled mutation.
func installGuidedPlace(ctx context.Context, ws Workspace, opts InstallOptions, locator marketplace.MarketplaceLocator) (*InstallResult, error) {
	targetID, localKind, _ := nameutil.SplitPlaceKind(locator.Kind)
	if opts.Scope != ScopeUser {
		return nil, fmt.Errorf("marketplace.profile.invalid-scope: place target %s requires user scope", targetID)
	}
	if opts.InstalledName != "" {
		return nil, fmt.Errorf("marketplace.profile.invalid-scope: --as is not supported for scoped adapter resources")
	}
	if opts.HasKind {
		return nil, fmt.Errorf("marketplace.profile.invalid-scope: --kind is not supported for scoped adapter resources")
	}
	intentOptions := config.LoadEffectiveOptions{RepoRoot: ws.RepoRoot(), LocalConfigDir: ws.LocalConfigDir()}
	intent := config.ReadIntent(ctx, intentOptions)
	if len(intent.Errors) > 0 {
		return nil, errors.Join(intent.Errors...)
	}
	if err := MarketplaceAllowlistError(intent); err != nil {
		return nil, fmt.Errorf("marketplace.profile.selection-invalid: %w", err)
	}
	evidence, lockErr := ReadDeployedLocks(ctx, intent)
	if lockErr != nil && !isMissingLockError(lockErr) {
		return nil, lockErr
	}
	reads, err := deployedPolicyReadAssertions(intent, evidence)
	if err != nil {
		return nil, err
	}
	effective := config.BindDeployedPlace(intent, evidence)
	if len(effective.Errors) > 0 {
		return nil, errors.Join(effective.Errors...)
	}
	interactive := opts.ConfirmAdapterTrust != nil
	var deployed targetprofile.ApprovalBinding
	var approvedProfile *targetprofile.Identity
	if !interactive {
		// Headless installs may only proceed for an already deployed, enabled,
		// exactly approved adapter; anything missing or unapproved cannot start
		// a network-acquisition or enable step.
		if !slices.Contains(effective.PlaceTargets, targetID) {
			return nil, fmt.Errorf("target.place.disabled: target %s is not enabled", targetID)
		}
		deployed, err = PrepareDeployedPlaceApproval(ctx, ws, targetID)
		if err != nil {
			return nil, fmt.Errorf("target.place.unavailable: target %s: %w", targetID, err)
		}
		if err := targetprofile.RequireApproval(deployed); err != nil {
			return nil, err
		}
		approvedProfile = &deployed.Profile
	}
	prepared, err := marketplace.NewResolver().PrepareScopedInstall(ctx, effective, opts.Marketplace, locator, approvedProfile)
	if err != nil {
		return nil, err
	}
	profile, err := targetprofile.Parse(prepared.Profile.Bytes, prepared.Profile.Identity)
	if err != nil {
		return nil, err
	}
	environment, err := currentPlaceApprovalEnvironment()
	if err != nil {
		return nil, err
	}
	binding, err := resolvePlaceApprovalBinding(profile, prepared.Profile.Identity, environment)
	if err != nil {
		return nil, err
	}
	if !interactive {
		// Headless: the newly resolved binding must match the deployed
		// approval before any write.
		if err := deployed.Match(binding); err != nil {
			return nil, fmt.Errorf("target.approval.context-changed: %w", err)
		}
	}
	baseline := intent.Layers[config.Organization].Settings().Harnesses
	userSettings := intent.Layers[config.UserPersonal].Settings()
	if userSettings.HasTargets || len(userSettings.Harnesses) > 0 {
		baseline = userSettings.Harnesses
	}
	configPath, err := ScopedConfigPath(ws.RepoRoot(), ScopeUser)
	if err != nil {
		return nil, fmt.Errorf("resolve config path: %w", err)
	}
	place := &preparedGuidedPlaceInstall{
		records: prepared.Records, binding: binding, profile: profile, reads: reads,
		adapterID: targetID, inheritedBaseline: baseline,
	}
	consentPlan := &marketplace.PreparedInstall{
		Entry: prepared.Entry, Revision: prepared.Resource,
		Pin: config.EnsureMarketplaceDirectPin(config.MarketplaceResourcePin{
			RegistryID:   prepared.Records[1].RegistryID,
			RegistrySlug: prepared.Records[1].RegistryName,
			Kind:         locator.Kind, Name: locator.Name,
			Revision: prepared.Records[1].Revision, Digest: prepared.Records[1].Revision,
		}),
	}
	if err := evaluateMarketplaceConsent(consentPlan, opts.AcceptRisk); err != nil {
		return nil, err
	}
	recordTrust := false
	switch approvalErr := targetprofile.RequireApproval(binding); {
	case approvalErr == nil:
	case errors.Is(approvalErr, targetprofile.ErrApprovalRequired):
		if !interactive {
			return nil, approvalErr
		}
		preview := DeployedPlaceTrustPreview{
			Binding: binding, Profile: profile,
			SelectedKinds: map[string]int{localKind: 1},
		}
		if err := opts.ConfirmAdapterTrust(preview); err != nil {
			return nil, err
		}
		recordTrust = true
	default:
		return nil, approvalErr
	}
	if err := place.checkBinding(); err != nil {
		return nil, err
	}
	if err := dependencytxn.ValidateReadAssertions(reads); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Admission granted: cache only the verified profile; the package archive
	// is downloaded by the normal sync path.
	if err := prepared.CacheVerifiedProfile(ctx); err != nil {
		return nil, err
	}
	var synced SyncResult
	_, err = mutateMarketplaceLayer(ctx, ws.RepoRoot(), ws.LocalConfigDir(), configPath, config.UserPersonal, false, func(m *MarketplaceLayerMutation) error {
		return m.IncludeGuidedPlaceInstall(prepared.Entry, place)
	}, func() ([]error, error) {
		current, err := PrepareDeployedPlaceApproval(ctx, ws, targetID)
		if err != nil {
			return nil, err
		}
		if err := binding.Match(current); err != nil {
			return nil, fmt.Errorf("target.approval.context-changed: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if recordTrust {
			if err := targetprofile.RecordApproval(current); err != nil {
				return nil, err
			}
		}
		var syncErr error
		synced, syncErr = silentSyncCollect(ctx, ws, silentSyncOptsForInstall(opts)...)
		if _, committed := synced.PlaceSync.Committed[targetID]; !committed {
			if syncErr != nil {
				return synced.Warnings, fmt.Errorf("target.place.install-incomplete: target %s was not committed: %w", targetID, syncErr)
			}
			return synced.Warnings, fmt.Errorf("target.place.install-incomplete: target %s was not committed", targetID)
		}
		if syncErr != nil {
			return synced.Warnings, syncErr
		}
		if err := verifyGuidedPlaceOwnership(targetID, localKind, prepared, place); err != nil {
			return synced.Warnings, err
		}
		return synced.Warnings, nil
	})
	if err != nil {
		return nil, err
	}
	return &InstallResult{
		Report: synced.Report, Installed: []string{locator.Name},
		RequirementWarnings: synced.Warnings,
	}, nil
}

// renderGuidedPlaceCandidate applies the adapter enable toggle to the staged
// config candidate before edits are collected.
func renderGuidedPlaceCandidate(configPath string, candidate config.LayerCandidate, place *preparedGuidedPlaceInstall) (config.LayerCandidate, error) {
	toggled, changed, err := config.RenderPlaceTargetToggle(configPath, candidate.Bytes, place.inheritedBaseline, place.adapterID, true)
	if err != nil {
		return candidate, err
	}
	if changed {
		candidate.Bytes = toggled
		candidate.Changed = true
	}
	return candidate, nil
}

func (p *preparedGuidedPlaceInstall) checkBinding() error {
	env, err := currentPlaceApprovalEnvironment()
	if err != nil {
		return err
	}
	current, err := resolvePlaceApprovalBinding(p.profile, p.binding.Profile, env)
	if err != nil {
		return err
	}
	return p.binding.Match(current)
}

func verifyGuidedPlaceOwnership(
	targetID, localKind string,
	prepared marketplace.PreparedScopedInstall,
	place *preparedGuidedPlaceInstall,
) error {
	incomplete := func(reason string, err error) error {
		if err != nil {
			return fmt.Errorf("target.place.install-incomplete: target %s %s: %w", targetID, reason, err)
		}
		return fmt.Errorf("target.place.install-incomplete: target %s %s", targetID, reason)
	}
	packageBinding := prepared.Resource.Assessment.HostPackageIdentity
	if packageBinding == nil {
		return incomplete("has no verified package binding", nil)
	}
	owner, err := ownership.Open(place.binding.CanonicalRoot, ownership.WithStateRoot(place.binding.CanonicalStateRoot))
	if err != nil {
		return incomplete("ownership could not be read", err)
	}
	snapshot, err := owner.SnapshotState()
	if err != nil {
		return incomplete("ownership could not be read", err)
	}
	switch kind := place.profile.Kinds[localKind]; kind.Deliver {
	case "place":
		projection, err := owner.PlaceFromSnapshot(snapshot)
		if err != nil {
			return incomplete("place ownership could not be projected", err)
		}
		wantID := placePackageID(prepared.Entry.URL, prepared.Resource.Coordinate)
		for _, pkg := range projection.Packages {
			if pkg.ID == wantID && pkg.Binding == *packageBinding {
				return nil
			}
		}
	case "register":
		projection, err := owner.RegisterFromSnapshot(snapshot)
		if err != nil {
			return incomplete("register ownership could not be projected", err)
		}
		for _, pkg := range projection.Installations {
			if pkg.MarketplaceID == prepared.Entry.InstanceID &&
				pkg.RegistryID == string(prepared.Resource.Coordinate.Registry) &&
				pkg.Kind == prepared.Resource.Coordinate.Kind && pkg.Name == prepared.Resource.Coordinate.Name &&
				pkg.Binding == *packageBinding && pkg.InstallationID == RegisterInstallationID(place.binding) {
				return nil
			}
		}
	}
	return incomplete("does not own the selected package", nil)
}

func mergeGuidedPlaceReadAssertions(
	prospective, original []dependencytxn.ReadAssertion,
) ([]dependencytxn.ReadAssertion, error) {
	reads := append([]dependencytxn.ReadAssertion(nil), prospective...)
	byRequested := make(map[string]dependencytxn.ReadAssertion, len(reads)+len(original))
	for _, read := range reads {
		byRequested[read.RequestedPath] = read
	}
	for _, read := range original {
		if previous, exists := byRequested[read.RequestedPath]; exists {
			if previous != read {
				return nil, fmt.Errorf("%w: guided install read changed at %s", dependencytxn.ErrGenerationConflict, read.RequestedPath)
			}
			continue
		}
		byRequested[read.RequestedPath] = read
		reads = append(reads, read)
	}
	sort.Slice(reads, func(i, j int) bool {
		return reads[i].RequestedPath < reads[j].RequestedPath
	})
	return reads, nil
}
