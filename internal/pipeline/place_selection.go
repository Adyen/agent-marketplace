package pipeline

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

// PreparedMarketplacePlaceSelection carries the verified adapter profile,
// assessed scoped resource, and exact lock records of a Marketplace adapter
// resource selection. Unlike the guided install it never enables or trusts the
// adapter and never syncs: committing writes only the authored selection.
type PreparedMarketplacePlaceSelection struct {
	options    InstallOptions
	configPath string
	entry      config.MarketplaceEntry
	prepared   marketplace.PreparedScopedInstall
	plan       *marketplace.PreparedInstall
	preview    string
}

// Preview returns the verified human-readable selection plan.
func (p *PreparedMarketplacePlaceSelection) Preview() string {
	if p == nil {
		return ""
	}
	return p.preview
}

// RiskFindingCount returns the number of findings that require acceptance.
func (p *PreparedMarketplacePlaceSelection) RiskFindingCount() int {
	if p == nil || p.plan == nil {
		return 0
	}
	return len(marketplaceInstallSummary(p.plan).Findings)
}

func placeSelectionConsentPlan(prepared marketplace.PreparedScopedInstall, locator marketplace.MarketplaceLocator) (*marketplace.PreparedInstall, error) {
	if len(prepared.Records) < 2 {
		return nil, errors.New("marketplace scoped install did not produce adapter and resource lock records")
	}
	record := prepared.Records[1]
	return &marketplace.PreparedInstall{
		Entry: prepared.Entry, Revision: prepared.Resource,
		Pin: config.EnsureMarketplaceDirectPin(config.MarketplaceResourcePin{
			RegistryID:   record.RegistryID,
			RegistrySlug: record.RegistryName,
			Kind:         locator.Kind, Name: locator.Name,
			Revision: record.Revision, Digest: record.Revision,
		}),
	}, nil
}

// PrepareMarketplacePlaceSelection resolves and verifies an exact Marketplace
// scoped adapter resource selection without mutating configuration, trusting
// the adapter, or requiring an interactive trust prompt.
func PrepareMarketplacePlaceSelection(ctx context.Context, opts InstallOptions) (*PreparedMarketplacePlaceSelection, error) {
	ObservePhase(ctx, PhasePrepare)
	locator, scoped := guidedInstallLocator(opts)
	if !scoped {
		return nil, errors.New("marketplace scoped adapter resource selection is required")
	}
	targetID, _, _ := nameutil.SplitPlaceKind(locator.Kind)
	if opts.Scope != ScopeUser {
		return nil, fmt.Errorf("marketplace.profile.invalid-scope: place target %s requires user scope", targetID)
	}
	if err := RecoverDependencyTransactions(ctx); err != nil {
		return nil, err
	}
	if err := ValidateConsumerIntent(ctx, opts.RepoRoot, opts.LocalConfigDir); err != nil {
		return nil, err
	}
	configPath, err := ScopedConfigPath(opts.RepoRoot, ScopeUser)
	if err != nil {
		return nil, fmt.Errorf("resolve config path: %w", err)
	}
	ws, err := workspaceForRoots(opts.RepoRoot, opts.LocalConfigDir)
	if err != nil {
		return nil, err
	}
	intent := config.ReadIntent(ctx, config.LoadEffectiveOptions{RepoRoot: ws.RepoRoot(), LocalConfigDir: ws.LocalConfigDir()})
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
	effective := config.BindDeployedPlace(intent, evidence)
	if len(effective.Errors) > 0 {
		return nil, errors.Join(effective.Errors...)
	}
	prepared, err := marketplace.NewResolver().PrepareScopedInstall(ctx, effective, opts.Marketplace, locator, nil)
	if err != nil {
		return nil, err
	}
	// This path does not sync, so the archive bytes the sync would verify are
	// verified now, before the selection is admitted.
	if err := prepared.VerifyResourcePackage(ctx); err != nil {
		return nil, err
	}
	plan, err := placeSelectionConsentPlan(prepared, locator)
	if err != nil {
		return nil, err
	}
	preview, err := marketplaceInstallPreview(plan)
	if err != nil {
		return nil, err
	}
	selection := &PreparedMarketplacePlaceSelection{
		options: opts, configPath: configPath, entry: prepared.Entry,
		prepared: prepared, plan: plan, preview: preview,
	}
	if err := evaluateMarketplaceConsent(plan, opts.AcceptRisk); err != nil {
		return selection, &MarketplaceConsentError{
			Preview:    preview,
			Summary:    marketplaceInstallSummary(plan),
			Acceptable: evaluateMarketplaceConsent(plan, true) == nil,
			Err:        err,
		}
	}
	return selection, nil
}

// CommitPreparedMarketplacePlaceSelection writes the verified selection into
// user configuration and the acquisition lock inside the journaled layer
// mutation. It does not record trust, enable the adapter, or sync.
func CommitPreparedMarketplacePlaceSelection(ctx context.Context, prepared *PreparedMarketplacePlaceSelection) (*InstallResult, error) {
	if prepared == nil {
		return nil, errors.New("marketplace adapter resource selection was not prepared")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := evaluateMarketplaceConsent(prepared.plan, true); err != nil {
		return nil, err
	}
	if err := RecoverDependencyTransactions(ctx); err != nil {
		return nil, err
	}
	if err := ValidateConsumerIntent(ctx, prepared.options.RepoRoot, prepared.options.LocalConfigDir); err != nil {
		return nil, err
	}
	if err := prepared.prepared.CacheVerifiedProfile(ctx); err != nil {
		return nil, err
	}
	_, err := MutateMarketplaceLayer(ctx, prepared.options.RepoRoot, prepared.options.LocalConfigDir, prepared.configPath, config.UserPersonal, func(m *MarketplaceLayerMutation) error {
		return m.IncludeVerifiedPlaceRecords(prepared.entry, prepared.prepared.Records)
	}, nil)
	if err != nil {
		return nil, err
	}
	return &InstallResult{Installed: []string{prepared.prepared.Resource.Coordinate.Name}}, nil
}

// ToggleMarketplacePlaceResource adds or removes a configured scoped adapter
// resource pin in the given configuration layer. Enabling authors the
// exact-revision include; disabling removes the user-owned request or writes a
// user exclusion over an organization selection.
func ToggleMarketplacePlaceResource(ctx context.Context, repoRoot, localConfigDir, configPath string, source config.Source, entry config.MarketplaceEntry, pin config.MarketplaceResourcePin, enable bool) error {
	if _, _, scoped := nameutil.SplitPlaceKind(pin.Kind); !scoped {
		return fmt.Errorf("pin kind %q is not a scoped adapter resource", pin.Kind)
	}
	_, err := MutateMarketplaceLayer(ctx, repoRoot, localConfigDir, configPath, source, func(m *MarketplaceLayerMutation) error {
		if enable {
			revision := cmp.Or(pin.Digest, pin.Revision)
			return m.IncludeVerifiedPlaceRecords(entry, []lockfile.MarketplaceResourceLock{{
				RegistryID: pin.RegistryID, RegistryName: pin.RegistrySlug,
				Kind: pin.Kind, Name: pin.Name, Revision: revision,
			}})
		}
		if source == config.UserPersonal && entry.Source == config.Organization {
			binding, err := m.editor.EnsureMarketplaceSource(entry.URL)
			if err != nil {
				return err
			}
			return m.editor.ExcludeMarketplaceLocator(binding, pin.RegistrySlug+"/"+nameutil.FormatPlaceKindDisplay(pin.Kind)+"/"+pin.Name)
		}
		binding, found, err := m.editor.LookupMarketplaceSource(entry.URL)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("marketplace endpoint %q is not declared in this layer", entry.URL)
		}
		m.endpoint = entry
		m.endpointS = true
		return m.editor.RemoveMarketplaceRequest(binding, config.V4ResourceRequest{
			SourceName: binding.Name,
			Locator:    pin.RegistrySlug + "/" + nameutil.FormatPlaceKindDisplay(pin.Kind) + "/" + pin.Name,
			Options:    config.V4ResourceOptions{Revision: cmp.Or(pin.Digest, pin.Revision)},
		})
	}, nil)
	return err
}

// ToggleDirectPlaceResource selects or deselects a scoped adapter resource in
// a configured Git or directory source. Enabling authors the include;
// deselecting an organization selection writes a user exclusion, and
// deselecting a user selection removes the include.
func ToggleDirectPlaceResource(target config.LayerTarget, entry config.RegistryEntry, kind, name string, enable bool) error {
	if _, _, scoped := nameutil.SplitPlaceKind(kind); !scoped {
		return fmt.Errorf("kind %q is not a scoped adapter resource", kind)
	}
	locator := nameutil.FormatPlaceKindDisplay(kind) + "/" + name
	return EditLayerAtPath(target, func(m *LayerMutation) error {
		var binding config.SourceBinding
		var err error
		found := false
		if !enable {
			binding, found, err = m.LookupRegistry(entry)
			if err != nil {
				return err
			}
		}
		if !found {
			binding, err = m.EnsureRegistry(entry)
			if err != nil {
				return err
			}
		}
		operation := config.SelectionExclude
		if enable {
			operation = config.SelectionInclude
		} else {
			// Deselecting a selection authored in this layer removes the
			// include; only an inherited (organization) selection needs a
			// user exclusion.
			for _, req := range m.editor.RenderedV4().Groups[binding.Name].Include {
				if req.Locator == locator {
					operation = config.SelectionRemoveInclude
					break
				}
			}
		}
		return m.Apply(binding, config.SelectionChange{Operation: operation, RawLocators: []string{locator}})
	})
}
