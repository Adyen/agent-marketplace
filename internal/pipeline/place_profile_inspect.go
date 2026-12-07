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
)

type PlaceProfileInspection struct {
	targetprofile.Identity
	Enabled  bool                   `json:"enabled"`
	Approval string                 `json:"approval"`
	Profile  *targetprofile.Profile `json:"profile,omitempty"`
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
	reader := deployedPlaceProfileReader(intent, evidence, effective.Merged, marketplace.DefaultCache())
	enabled := make(map[string]bool, len(effective.PlaceTargets))
	for _, targetID := range effective.PlaceTargets {
		enabled[targetID] = true
	}

	if selector != "" {
		return inspectOnePlaceProfile(ctx, selector, selected, enabled, reader, environment)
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
		inspection, err := loadPlaceProfileInspection(ctx, identity, selected, enabled, reader, environment)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			inspection = PlaceProfileInspection{
				Identity: identity, Enabled: selected[identity.TargetID] == identity && enabled[identity.TargetID],
				Approval: "profile-unavailable",
			}
		}
		inspection.Profile = nil
		inspections = append(inspections, inspection)
	}
	return inspections, nil
}

func inspectOnePlaceProfile(
	ctx context.Context,
	selector string,
	selected map[string]targetprofile.Identity,
	enabled map[string]bool,
	reader PlaceProfileReader,
	environment targetprofile.ApprovalEnvironment,
) ([]PlaceProfileInspection, error) {
	explicitBuiltin := strings.HasPrefix(selector, "builtin:")
	targetID := strings.TrimPrefix(selector, "builtin:")
	if targetID == "" {
		return nil, targetProfileNotFound(targetID)
	}
	identity, configured := selected[targetID]
	if explicitBuiltin || !configured {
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
	inspection, err := loadPlaceProfileInspection(ctx, identity, selected, enabled, reader, environment)
	if err != nil {
		return nil, err
	}
	return []PlaceProfileInspection{inspection}, nil
}

func loadPlaceProfileInspection(
	ctx context.Context,
	identity targetprofile.Identity,
	selected map[string]targetprofile.Identity,
	enabled map[string]bool,
	reader PlaceProfileReader,
	environment targetprofile.ApprovalEnvironment,
) (PlaceProfileInspection, error) {
	configured := selected[identity.TargetID] == identity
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
		inspection.Approval = "pending-approval"
		if binding, bindErr := resolvePlaceApprovalBinding(profile, identity, environment); bindErr == nil {
			if err := targetprofile.RequireApproval(binding); err == nil {
				inspection.Approval = "approved"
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
	return fmt.Errorf("target.profile.not-found: no matching target profile was found for %q", targetID)
}
