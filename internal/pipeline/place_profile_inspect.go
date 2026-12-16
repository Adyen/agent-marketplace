package pipeline

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

type PlaceProfileInspection struct {
	targetprofile.Identity
	Enabled       bool                   `json:"enabled"`
	Approval      string                 `json:"approval"`
	SelectedCount int                    `json:"selected_count"`
	Profile       *targetprofile.Profile `json:"profile,omitempty"`
}

func countSelectedPlaceResources(merged *config.Config) map[string]map[string]int {
	counts := make(map[string]map[string]int)
	if merged == nil {
		return counts
	}
	seen := make(map[string]struct{})
	add := func(targetID, localKind, name string) {
		key := targetID + "\x00" + localKind + "\x00" + name
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		if counts[targetID] == nil {
			counts[targetID] = make(map[string]int)
		}
		counts[targetID][localKind]++
	}
	for _, entry := range merged.Marketplaces {
		if entry.Source != config.Organization && entry.Source != config.UserPersonal {
			continue
		}
		for _, res := range entry.Resources {
			if targetID, localKind, ok := nameutil.SplitPlaceKind(res.Kind); ok {
				add(targetID, localKind, res.Name)
			}
		}
	}
	for _, entry := range merged.Registries {
		if entry.Source != config.Organization && entry.Source != config.UserPersonal {
			continue
		}
		for _, req := range entry.V4PlaceRequests {
			targetID, localKind, ok := nameutil.SplitPlaceKind(req.Kind)
			if !ok || resolver.DirectPlaceRequestExcluded(entry, req, merged.Registries) {
				continue
			}
			add(targetID, localKind, req.Name)
		}
	}
	return counts
}

func totalSelectedForAdapter(byKind map[string]int) int {
	total := 0
	for _, n := range byKind {
		total += n
	}
	return total
}

func InspectPlaceProfiles(ctx context.Context, ws Workspace, selector string) ([]PlaceProfileInspection, error) {
	if err := ws.validate(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	environment, err := currentPlaceApprovalEnvironment()
	if err != nil {
		return nil, err
	}
	if err := dependencytxn.CheckPending(filepath.Join(environment.CanonicalStateRoot, "dependencies")); err != nil {
		return nil, err
	}
	intent := config.ReadIntent(ctx, config.LoadEffectiveOptions{
		RepoRoot: ws.RepoRoot(), LocalConfigDir: ws.LocalConfigDir(),
	})
	if len(intent.Errors) > 0 {
		return nil, errors.Join(intent.Errors...)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	evidence, err := ReadDeployedLocks(ctx, intent)
	if err != nil {
		return nil, err
	}
	effective := config.BindDeployedPlace(intent, evidence)
	if len(effective.Errors) > 0 {
		return nil, errors.Join(effective.Errors...)
	}
	if effective.Merged == nil {
		effective.Merged = &config.Config{}
	}
	selected, err := effective.Merged.SelectedMarketplaceProfiles()
	if err != nil {
		return nil, err
	}
	// Direct local-directory and pinned-Git adapters are configured through
	// place requests rather than Marketplace pins; discover them read-only so
	// `adapter list` sees every configured adapter. `adapter show` resolves
	// through the deployed selector, which preserves source ambiguity instead
	// of silently choosing the first source.
	directProfiles := make(map[targetprofile.Identity][]byte)
	directConfigured := make(map[targetprofile.Identity]bool)
	var directIdentities []targetprofile.Identity
	for _, entry := range effective.Merged.Registries {
		if entry.Source != config.Organization && entry.Source != config.UserPersonal {
			continue
		}
		for _, request := range entry.V4PlaceRequests {
			if request.Kind != nameutil.TargetProfileKind {
				continue
			}
			identity, raw, readErr := readDirectPlaceProfile(ctx, entry, evidence, request.Name)
			if readErr != nil {
				identity = targetprofile.Identity{TargetID: request.Name}
			} else {
				directProfiles[identity] = raw
			}
			directIdentities = append(directIdentities, identity)
			if !resolver.DirectPlaceRequestExcluded(entry, request, effective.Merged.Registries) {
				directConfigured[identity] = true
			}
		}
	}
	lockedReader := deployedPlaceProfileReader(intent, evidence, effective.Merged, marketplace.DefaultCache())
	reader := func(ctx context.Context, identity targetprofile.Identity, mode resolver.MarketplaceResolveMode) ([]byte, error) {
		if raw, ok := directProfiles[identity]; ok {
			return append([]byte(nil), raw...), nil
		}
		return lockedReader(ctx, identity, mode)
	}
	enabled := make(map[string]bool, len(effective.PlaceTargets))
	for _, targetID := range effective.PlaceTargets {
		enabled[targetID] = true
	}
	configured := func(identity targetprofile.Identity) bool {
		return selected[identity.TargetID] == identity || directConfigured[identity]
	}

	selectedCounts := countSelectedPlaceResources(effective.Merged)

	if selector != "" {
		inspections, err := inspectOnePlaceProfile(ctx, selector, intent, evidence, effective.Merged,
			enabled, configured, reader, environment)
		if err == nil && len(inspections) > 0 {
			inspections[0].SelectedCount = totalSelectedForAdapter(selectedCounts[inspections[0].TargetID])
		}
		return inspections, err
	}

	identities := make([]targetprofile.Identity, 0, len(selected)+len(targetprofile.BuiltinProfileIDs()))
	seen := make(map[targetprofile.Identity]struct{}, cap(identities))
	for _, targetID := range targetprofile.BuiltinProfileIDs() {
		_, identity, err := targetprofile.BuiltinProfile(targetID)
		if err != nil {
			return nil, err
		}
		identities = appendPlaceProfileIdentity(identities, seen, identity)
	}
	for _, identity := range selected {
		identities = appendPlaceProfileIdentity(identities, seen, identity)
	}
	for _, identity := range directIdentities {
		identities = appendPlaceProfileIdentity(identities, seen, identity)
	}
	sort.Slice(identities, func(i, j int) bool {
		if identities[i].TargetID != identities[j].TargetID {
			return identities[i].TargetID < identities[j].TargetID
		}
		return identities[i].SourceID < identities[j].SourceID
	})

	inspections := make([]PlaceProfileInspection, 0, len(identities))
	for _, identity := range identities {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		inspection, err := loadPlaceProfileInspection(ctx, identity, configured(identity), enabled, reader, environment)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			inspection = PlaceProfileInspection{
				Identity: identity, Enabled: configured(identity) && enabled[identity.TargetID],
				Approval: "adapter-unavailable",
			}
		}
		inspection.SelectedCount = totalSelectedForAdapter(selectedCounts[identity.TargetID])
		inspection.Profile = nil
		inspections = append(inspections, inspection)
	}
	return inspections, nil
}

func inspectOnePlaceProfile(
	ctx context.Context,
	selector string,
	intent config.Intent,
	evidence config.Evidence,
	cfg *config.Config,
	enabled map[string]bool,
	configured func(targetprofile.Identity) bool,
	reader PlaceProfileReader,
	environment targetprofile.ApprovalEnvironment,
) ([]PlaceProfileInspection, error) {
	explicitBuiltin := strings.HasPrefix(selector, "builtin:")
	targetID := strings.TrimPrefix(selector, "builtin:")
	if targetID == "" {
		return nil, targetProfileNotFound(targetID)
	}
	var identity targetprofile.Identity
	if !explicitBuiltin {
		selectProfile := deployedPlaceProfileSelector(intent, evidence, cfg, marketplace.DefaultCache())
		resolved, _, err := selectProfile(ctx, targetID, resolver.MarketplaceResolveModeCachedNoFetch)
		if err == nil {
			identity = resolved
		} else if !strings.Contains(err.Error(), "has no selected profile") {
			return nil, err
		}
	}
	if identity == (targetprofile.Identity{}) {
		var exists bool
		var err error
		identity, exists, err = shippedPlaceProfileIdentity(targetID)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, targetProfileNotFound(targetID)
		}
	}
	inspection, err := loadPlaceProfileInspection(ctx, identity, configured(identity), enabled, reader, environment)
	if err != nil {
		return nil, err
	}
	return []PlaceProfileInspection{inspection}, nil
}

func loadPlaceProfileInspection(
	ctx context.Context,
	identity targetprofile.Identity,
	configured bool,
	enabled map[string]bool,
	reader PlaceProfileReader,
	environment targetprofile.ApprovalEnvironment,
) (PlaceProfileInspection, error) {
	inspection := PlaceProfileInspection{
		Identity: identity, Enabled: configured && enabled[identity.TargetID],
		Approval: "not-selected",
	}
	raw, err := reader(ctx, identity, resolver.MarketplaceResolveModeCachedNoFetch)
	if err != nil {
		return PlaceProfileInspection{}, err
	}
	profile, err := targetprofile.Parse(raw, identity)
	if err != nil {
		return PlaceProfileInspection{}, err
	}
	inspection.Profile = &profile
	if configured {
		inspection.Approval = "pending-trust"
		if binding, bindErr := resolvePlaceApprovalBinding(profile, identity, environment); bindErr == nil {
			if err := targetprofile.RequireApproval(binding); err == nil {
				inspection.Approval = "trusted"
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return PlaceProfileInspection{}, err
	}
	return inspection, nil
}

func appendPlaceProfileIdentity(
	identities []targetprofile.Identity,
	seen map[targetprofile.Identity]struct{},
	identity targetprofile.Identity,
) []targetprofile.Identity {
	if _, exists := seen[identity]; exists {
		return identities
	}
	seen[identity] = struct{}{}
	return append(identities, identity)
}

func shippedPlaceProfileIdentity(targetID string) (targetprofile.Identity, bool, error) {
	for _, id := range targetprofile.BuiltinProfileIDs() {
		if id != targetID {
			continue
		}
		_, identity, err := targetprofile.BuiltinProfile(id)
		return identity, true, err
	}
	return targetprofile.Identity{}, false, nil
}

func targetProfileNotFound(targetID string) error {
	return fmt.Errorf("target.profile.not-found: no matching adapter was found for %q", targetID)
}
