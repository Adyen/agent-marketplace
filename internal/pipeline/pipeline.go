package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Adyen/agent-marketplace/internal/backup"
	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/harness"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/sourcerevision"
	"github.com/Adyen/agent-marketplace/internal/telemetry"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/compile"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/plugindecode"
	targetmeta "github.com/Adyen/agent-marketplace/pkg/harness-compilation/target"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

// syncPhaseHookContextKey is an internal deterministic concurrency-test seam.
// Production callers never install it.
type syncPhaseHookContextKey struct{}

type Loaders struct {
	Org    func() (*config.Config, error)
	Global func() (*config.Config, error)
	Repo   func() (*config.Config, error)
	Local  func() (*config.LocalConfig, error)
}

type ResolveOptions struct {
	// Workspace is the single root-bearing field: it carries the validated
	// repository, local-config, and derived materialization roots shared by
	// Resolve and Sync.
	Workspace          Workspace
	CatalogMode        catalog.LoadMode
	Offline            bool
	Loaders            Loaders
	CatalogOption      []catalog.LoadOption
	Gitignore          bool
	NoBackup           bool
	NoConfigBackup     bool
	UserConfigSnapshot *UserConfigSnapshot
	RequireTargetSet   bool
	// EffectiveOpts overrides the paths used by LoadEffective.
	EffectiveOpts config.LoadEffectiveOptions
	// IgnoreBlockedRegistries treats RegistryURLBlockedError from the allowlist
	// validation as non-fatal. Used by the remove path so a previously-allowed
	// registry can still be removed after the policy is tightened.
	IgnoreBlockedRegistries bool
	// SkipInventory suppresses recording for internal pre-mutation lookups. The
	// post-mutation Resolve performed by sync remains the reported generation.
	SkipInventory      bool
	ReadOnlyExactLocks bool
	// AllowMissingReadOnlyLocks lets read-only inspection fall back to the
	// mutable registry cache for layers that have no lockfile. Present locks
	// remain exact and malformed or stale locks still fail closed.
	AllowMissingReadOnlyLocks           bool
	ExactLockLease                      func(context.Context) (func(), error)
	LockMetadata                        []LockMetadata
	MarketplaceRevocationPolicy         resolver.MarketplaceRevocationPolicy
	KeepRemovedMarketplacePinsFromCache bool
	// MarketplaceMode overrides the mode derived from CatalogMode when set,
	// except that Offline always forces CachedNoFetch.
	MarketplaceMode                       *resolver.MarketplaceResolveMode
	marketplaceInstall                    *marketplace.PreparedInstall
	marketplaceInstallSource              config.Source
	verifiedMarketplaceRevisions          *marketplace.VerifiedRevisions
	marketplacePinsToSkip                 map[marketplacePinIdentity]bool
	retainedMarketplacePins               []materialize.RetainedMarketplacePin
	MarketplaceLockEvidenceStrict         bool
	MarketplaceReportArchiveEvidenceDrift bool
	// ConfigLoadMode selects organization-lock loading semantics; the default
	// is online. Offline and cached-only catalog operations always force strict
	// loading, preserving their existing requirement for on-disk evidence.
	ConfigLoadMode ConfigLoadMode
	// MarketplaceSourceFilter limits Marketplace resolution to entries owned by
	// the selected sources. It is applied only to the resolver's view and does
	// not change the effective configuration returned to callers.
	MarketplaceSourceFilter func(config.Source) bool
	// MarketplacePinsToSkip lists pins classified as missing by the current
	// update.
	MarketplacePinsToSkip  []MarketplacePinUpdate
	BrowsingConfigReady    func(*config.Config)
	ProvisionalConfigReady func(*config.Config, *config.LocalConfig)
	ConfigReady            func(*config.Config, []hcc.Target)
	// MarketplaceArtifactsFromCache resolves Marketplace selections into
	// materializable artifacts from verified local cache evidence during
	// inspect-mode resolution — exactly the semantics offline sync uses. No
	// artifacts are downloaded and no config or lock file is written; the
	// inspect-mode pin table is computed unchanged. Status, doctor, and list set
	// it; every other caller keeps metadata-only inspect behavior.
	MarketplaceArtifactsFromCache bool
	// ReportDeclaredHarnesses preserves the parsed target set for status output.
	ReportDeclaredHarnesses bool
	// EnablePlaceSync enables deployed-lock-backed place input capture for
	// headless sync and sync --check resolution.
	EnablePlaceSync bool
}

type ResolveResult struct {
	OrgCfg               *config.Config
	GlobalCfg            *config.Config
	RepoCfg              *config.Config
	LocalCfg             *config.LocalConfig
	MergedCfg            *config.Config
	LoadedCfg            *config.Config
	MaterializationModes config.MaterializationModes
	CatalogLoad          catalog.LoadResult
	Resolved             []resolver.ResolvedArtifact
	PluginPlan           catalog.PluginSelectionPlan
	// ImpliedPreview is the advisory closure computed while requires.expand
	// is disabled; it is never part of Resolved.
	ImpliedPreview        []resolver.ResolvedArtifact
	LockMetadata          []LockMetadata
	MarketplaceStatuses   []marketplace.PinStatus
	MarketplaceInspection *marketplace.Inspection
	// MarketplaceArtifactResolver resolves Marketplace selections to artifacts
	// from the verified local cache. It is set only when
	// MarketplaceArtifactsFromCache was honored, and lets a caller that
	// re-resolves outside the pipeline — status's local-exclude diff — select
	// the same Marketplace artifacts the pipeline did.
	MarketplaceArtifactResolver resolver.MarketplaceResolver
	ConfigErrors                []error
	CatalogErrors               []error
	ResolveErrors               []error
	Errors                      []error
	Warnings                    []error
	TargetHarnesses             []hcc.Target
	TargetHarnessSource         config.Source
	// DeclaredTargetHarnesses holds parsed declarations for reports when lock binding fails.
	DeclaredTargetHarnesses     []hcc.Target
	DeclaredTargetHarnessSource config.Source
	// MachineTargetHarnesses is the target set for output selected by the user
	// and organization layers. Repository configuration never narrows it.
	MachineTargetHarnesses         []hcc.Target
	MachineTargetHarnessSource     config.Source
	DeclaredMachineTargetHarnesses []hcc.Target
	DeclaredMachineTargetSource    config.Source
	Managed                        bool
	Diagnostics                    config.ManagedInstallationDiagnostics
	// SelectedCollections are display-only collection roots that were
	// selected but expanded into members in Resolved. Never materialize them.
	SelectedCollections  []resolver.ResolvedArtifact
	placeTargets         []string
	placeProfileReader   PlaceProfileReader
	placeProfileSelector PlaceProfileSelector
	placeConfig          *config.Config
	placeEvidence        config.Evidence
	placeSelectionReads  []dependencytxn.ReadAssertion
	placePreapprovals    []config.PlacePreapproval
}

// DisplayArtifacts returns the materializable artifacts followed by the
// display-only collection roots. Use it only for presentation; materialization
// and drift must keep reading Resolved.
func (r ResolveResult) DisplayArtifacts() []resolver.ResolvedArtifact {
	return slices.Concat(r.Resolved, r.SelectedCollections)
}

// StatusCompiledMarketplaceConfig removes virtual place pins from the
// compiled-resource view used by status follow-up resolution.
func StatusCompiledMarketplaceConfig(cfg *config.Config) *config.Config {
	compiled, _ := marketplaceConfigViews(cfg, true, nil)
	return compiled
}

// TargetHarnessSetMissingError is returned by Resolve/Sync when no effective
// target harness set is configured.
type TargetHarnessSetMissingError struct{}

func (e *TargetHarnessSetMissingError) Error() string {
	return "no machine-wide target harness set configured; add harnesses to ~/.agents/config.yaml"
}

// Remediation returns a user-facing hint about how to configure the target set.
func (e *TargetHarnessSetMissingError) Remediation() string {
	return "add 'harnesses: [factory, claude, ...]' to the project or user config"
}

type SyncResult struct {
	ResolveResult
	Report           *materialize.Report
	PluginDeliveries []PluginDeliveryChoice
	PlaceSync        PlaceSyncResult

	// CatalogTrustErrors are the hard failures raised BEFORE materialization:
	// config load/validation, catalog load, and resolve. They are the errors
	// that make this run's view of the registries unreliable — while any of
	// them is present, "selected but not found" may mean "unreachable", not
	// "removed upstream".
	//
	// MaterializeErrors are the hard failures raised AFTER the catalog was read
	// and the selections resolved: Place deployment and backup failures, materialize diagnostics
	// promoted to errors, and the materialize.Run error itself. They say
	// nothing about whether the catalog was trustworthy.
	//
	// Both are disjoint subsets of Errors, which stays the single flat list
	// callers join for the exit code. The split exists because bead
	// agent-marketplace-tbjf found `--prune-stale` gated on len(Errors) == 0:
	// a compile failure in one unrelated resource silently disabled pruning of
	// selections that were verifiably gone. Callers that need the distinction
	// must read these fields rather than string-match or type-sniff Errors.
	CatalogTrustErrors []error
	MaterializeErrors  []error
}

type PluginDeliveryChoice struct {
	Plugin   string
	Target   string
	Delivery string
}

// hccTargetsFromStrings converts a []string harness list into []hcc.Target.
func hccTargetsFromStrings(targets []string) []hcc.Target {
	if targets == nil {
		return nil
	}
	out := make([]hcc.Target, len(targets))
	for i, t := range targets {
		out[i] = hcc.Target(t)
	}
	return out
}

func marketplaceConfigViews(cfg *config.Config, enablePlaceSync bool, sourceFilter func(config.Source) bool) (*config.Config, *config.Config) {
	if cfg == nil || (!enablePlaceSync && sourceFilter == nil) {
		return cfg, cfg
	}
	compiled := *cfg
	compiled.Marketplaces = nil
	place := *cfg
	place.Marketplaces = nil
	if enablePlaceSync {
		compiled.Registries = slices.DeleteFunc(slices.Clone(cfg.Registries), func(entry config.RegistryEntry) bool {
			return entry.V4PlaceOnly
		})
		place.Registries = slices.Clone(cfg.Registries)
	}
	for _, entry := range cfg.Marketplaces {
		if sourceFilter != nil && !sourceFilter(entry.Source) {
			continue
		}
		place.Marketplaces = append(place.Marketplaces, entry)
		if !enablePlaceSync {
			compiled.Marketplaces = append(compiled.Marketplaces, entry)
			continue
		}
		scopedSelections := make(map[config.MarketplaceSelection]struct{})
		for _, pin := range entry.Resources {
			_, _, scoped := nameutil.SplitPlaceKind(pin.Kind)
			if !scoped {
				continue
			}
			for _, selection := range pin.SelectedBy.List() {
				scopedSelections[selection] = struct{}{}
			}
		}
		hadResources := len(entry.Resources) > 0
		entry.Resources = slices.DeleteFunc(slices.Clone(entry.Resources), func(pin config.MarketplaceResourcePin) bool {
			_, _, scoped := nameutil.SplitPlaceKind(pin.Kind)
			return pin.Kind == nameutil.TargetProfileKind || scoped
		})
		for i := range entry.Resources {
			pin := &entry.Resources[i]
			if pin.Kind != "collection" {
				continue
			}
			selection := config.MarketplaceSelection{RegistryID: pin.RegistryID, Name: pin.Name, Revision: pin.Revision}
			_, pin.PlaceCollectionExpanded = scopedSelections[selection]
		}
		if hadResources && len(entry.Resources) == 0 {
			continue
		}
		compiled.Marketplaces = append(compiled.Marketplaces, entry)
	}
	return &compiled, &place
}

// targetHarnessSetFromEC returns the effective target harness set and its
// source from an EffectiveConfig. Project-level harnesses win, followed by
// user-personal and organization defaults.
func targetHarnessSetFromEC(ec config.EffectiveConfig) ([]hcc.Target, config.Source) {
	if ec.TargetHarnessSource != config.SourceUnset {
		return hccTargetsFromStrings(ec.TargetHarnesses), ec.TargetHarnessSource
	}
	if ec.Repo.Config != nil && len(ec.Repo.Config.Harnesses) > 0 {
		return hccTargetsFromStrings(ec.Repo.Config.Harnesses), config.RepoCommitted
	}
	if ec.User.Config != nil && len(ec.User.Config.Harnesses) > 0 {
		return hccTargetsFromStrings(ec.User.Config.Harnesses), config.UserPersonal
	}
	if ec.Organization.Config != nil && len(ec.Organization.Config.Harnesses) > 0 {
		return hccTargetsFromStrings(ec.Organization.Config.Harnesses), ec.Organization.Source
	}
	return nil, config.SourceUnset
}

// machineTargetHarnessSetFromEC returns the target set for output selected by
// the user and organization layers: the user list, then the organization list.
// Only when neither declares targets does it fall back to the repository set,
// so a repository cannot narrow output that machine layers selected.
func machineTargetHarnessSetFromEC(ec config.EffectiveConfig, repository []hcc.Target, repositorySource config.Source) ([]hcc.Target, config.Source) {
	if harnesses, source := config.MachineHarnesses(ec.User.Config, ec.Organization.Config); source != config.SourceUnset {
		return hccTargetsFromStrings(harnesses), source
	}
	return slices.Clone(repository), repositorySource
}

// CatalogTrusted reports whether this run's view of the registries is reliable
// enough to conclude that a selected-but-absent resource is genuinely gone
// upstream rather than merely unreachable. It is the gate `sync --prune-stale`
// consults before removing anything from a user's config.
func (r SyncResult) CatalogTrusted() bool { return len(r.CatalogTrustErrors) == 0 }

// addMaterializeError records a post-resolve failure in both MaterializeErrors
// (the category) and Errors (the flat list that drives the exit code). Every
// append after the catalog has been read goes through here so the two cannot
// drift apart, which is what would silently re-introduce the tbjf bug.
func (r *SyncResult) addMaterializeError(errs ...error) {
	r.MaterializeErrors = append(r.MaterializeErrors, errs...)
	r.Errors = append(r.Errors, errs...)
}

// SoftWarnings derives the advisory warnings implied by a ResolveResult's
// catalog and resolve errors: overlaps, name collisions, soft
// selected-not-found, soft malformed selections, collection-member ambiguity,
// and the other resolver warnings.
//
// Resolve deliberately leaves these in CatalogErrors/ResolveErrors rather than
// promoting them, because whether an unresolved selection is advisory or fatal
// is the CALLER's policy (`sync --strict` makes some of them fatal). This
// function is the one place that classification lives, so `sync`, `sync
// --check` and any future caller cannot drift apart: `sync --check` used to
// have no equivalent at all and silently showed none of them.
//
// The returned slice excludes ResolveResult.Warnings, which the caller already
// has; append it to that list rather than using it alone.
func SoftWarnings(resolved ResolveResult) []error {
	var warnings []error
	// Surface catalog overlap warnings as soft warnings for parity with the
	// status command's WARNINGS section.
	for _, catErr := range resolved.CatalogErrors {
		if catalog.IsOverlapWarning(catErr) {
			warnings = append(warnings, catErr)
		}
	}
	for _, resolveErr := range resolved.ResolveErrors {
		if resolver.IsNameCollision(resolveErr) || resolver.IsSoftSelectedNotFound(resolveErr) || resolver.IsWarning(resolveErr) {
			warnings = append(warnings, resolveErr)
		}
		// A path-less collection member that several configured locations of
		// the same repository provide is reported, not fatal: the resolver
		// still binds one deterministically.
		if resolver.IsCollectionMemberAmbiguity(resolveErr) {
			warnings = append(warnings, resolveErr)
		}
		// A present-but-malformed selection is reported at the same severity as
		// a stale one so an unfixable registry-side syntax error does not fail
		// every consumer's sync — but with the opposite remediation.
		if resolver.IsSoftSelectedMalformed(resolveErr) {
			warnings = append(warnings, resolveErr)
		}
	}
	return warnings
}

// filterBlockedRegistryErrors removes RegistryURLBlockedError values from errs,
// logging each ignored error as a warning. It returns the remaining errors.
func filterBlockedRegistryErrors(errs []error) ([]error, bool) {
	filtered := make([]error, 0, len(errs))
	ignored := false
	for _, err := range errs {
		if config.IsRegistryURLBlockedError(err) {
			slog.Warn("ignoring blocked registry error during remove", "error", err)
			ignored = true
			continue
		}
		filtered = append(filtered, err)
	}
	return filtered, ignored
}

// ResolveWithExactLockLease keeps the single read-only exact-cache lease used
// by resolution alive until release is called. It is intended for callers that
// consume resolved snapshot paths after Resolve returns.
func ResolveWithExactLockLease(ctx context.Context, opts ResolveOptions) (ResolveResult, func()) {
	return resolve(ctx, opts)
}

func Resolve(ctx context.Context, opts ResolveOptions) ResolveResult {
	result, release := resolve(ctx, opts)
	release()
	return result
}

func resolve(ctx context.Context, opts ResolveOptions) (result ResolveResult, releaseExactLease func()) {
	releaseExactLease = func() {}
	ctx, closeRevisionSession := sourcerevision.WithSession(ctx)
	start := time.Now()
	if opts.Offline {
		opts.CatalogMode = catalog.LoadModeInspect
	}
	slog.Debug("pipeline resolve start", "repo_root", opts.Workspace.RepoRoot(), "catalog_mode", opts.CatalogMode, "offline", opts.Offline)
	result.LockMetadata = append([]LockMetadata(nil), opts.LockMetadata...)
	// Every early return below must still hand back a valid policy: an unset
	// mode matches neither "symlink" nor "file" and would silently pick a
	// branch in materialize.Run for callers that materialize before checking
	// Errors.
	result.MaterializationModes = config.DefaultMaterializationModes()

	tel := telemetry.TelemetryFromContext(ctx)
	var resolveSpan telemetry.Span
	if tel != nil {
		ctx, resolveSpan = tel.StartSpan(ctx, "agent_marketplace.pipeline.resolve", nil)
	}
	defer func() {
		registries := 0
		if result.MergedCfg != nil {
			registries = len(result.MergedCfg.Registries)
		}
		slog.Debug("pipeline resolve end",
			"duration_ms", time.Since(start).Milliseconds(),
			"registries", registries,
			"resolved", len(result.Resolved),
			"config_errors", len(result.ConfigErrors),
			"catalog_errors", len(result.CatalogErrors),
			"resolve_errors", len(result.ResolveErrors),
			"errors", len(result.Errors),
		)
		if tel != nil && !opts.SkipInventory {
			recordResolvedInventory(ctx, result)
		}
		if resolveSpan != (telemetry.Span{}) {
			resolveSpan.SetAttributes(resolveResultAttrs(result, time.Since(start)))
			resolveSpan.End()
		}
	}()
	defer func() {
		if closeErr := closeRevisionSession(); closeErr != nil {
			result.Errors = append(result.Errors, closeErr)
		}
	}()

	if ctx.Err() != nil {
		result.Errors = []error{ctx.Err()}
		return result, releaseExactLease
	}
	// The Workspace is the only root-bearing value: reject a zero Workspace
	// and any EffectiveOpts root override that conflicts with it before a
	// config loader, catalog read, backup, or materialization can act on
	// disagreeing roots.
	if err := opts.Workspace.validate(); err != nil {
		result.Errors = []error{err}
		return result, releaseExactLease
	}
	if err := checkEffectiveOptsRoots(opts.EffectiveOpts, opts.Workspace); err != nil {
		result.Errors = []error{err}
		return result, releaseExactLease
	}
	if opts.ExactLockLease != nil {
		release, err := opts.ExactLockLease(ctx)
		if err != nil {
			result.Errors = []error{fmt.Errorf("acquire and revalidate exact locks before resolution: %w", err)}
			return result, releaseExactLease
		}
		if release != nil {
			releaseExactLease = release
		}
		ctx = cache.ContextWithExactGitNamespaceLease(ctx)
	}
	var ec config.EffectiveConfig
	var transientOrganizationMarketplaceLock transientOrganizationMarketplaceLockUse

	ObservePhase(ctx, PhaseConfigure)

	var configLoadSpan telemetry.Span
	if tel != nil {
		_, configLoadSpan = tel.StartSpan(ctx, "agent_marketplace.pipeline.config_load", nil)
	}
	defer func() {
		if configLoadSpan != (telemetry.Span{}) {
			configLoadSpan.SetAttributes(configLoadAttrs(ec))
			configLoadSpan.End()
		}
	}()

	effectiveOpts := opts.EffectiveOpts
	if effectiveOpts.RepoRoot == "" {
		effectiveOpts.RepoRoot = opts.Workspace.RepoRoot()
	}
	if effectiveOpts.LocalConfigDir == "" {
		effectiveOpts.LocalConfigDir = opts.Workspace.LocalConfigDir()
	}
	loadMode := opts.ConfigLoadMode
	if opts.Offline || opts.CatalogMode == catalog.LoadModeCachedNoFetch {
		loadMode = ConfigLoadStrict
	}
	provisionalEmitted := false
	provisionalReady := opts.ProvisionalConfigReady
	if provisionalReady != nil {
		provisionalReady = func(merged *config.Config, local *config.LocalConfig) {
			provisionalEmitted = true
			opts.ProvisionalConfigReady(merged, local)
		}
	}
	useLoaders := opts.Loaders.Org != nil || opts.Loaders.Global != nil || opts.Loaders.Repo != nil || opts.Loaders.Local != nil
	var intentReady func(config.Intent)
	if opts.ReportDeclaredHarnesses {
		intentReady = func(intent config.Intent) {
			targets, source := intent.TargetHarnesses()
			machineTargets, machineSource := intent.MachineTargetHarnesses()
			result.DeclaredTargetHarnesses = hccTargetsFromStrings(targets)
			result.DeclaredTargetHarnessSource = source
			result.DeclaredMachineTargetHarnesses = hccTargetsFromStrings(machineTargets)
			result.DeclaredMachineTargetSource = machineSource
		}
	}
	var deployedIntent config.Intent
	var deployedEvidence config.Evidence
	var deployedEvidenceCaptured bool
	loadEffectiveForResolve := func() (config.EffectiveConfig, transientOrganizationMarketplaceLockUse) {
		var deployedCallback func(config.Intent, config.Evidence)
		if opts.EnablePlaceSync {
			deployedCallback = func(intent config.Intent, evidence config.Evidence) {
				deployedIntent, deployedEvidence, deployedEvidenceCaptured = intent, evidence, true
			}
		}
		return loadEffective(
			ctx, loadMode, effectiveOpts, opts.MarketplaceRevocationPolicy,
			opts.BrowsingConfigReady, provisionalReady, intentReady, deployedCallback,
		)
	}
	if useLoaders {
		loaders := opts.Loaders
		if loaders.Org == nil {
			loaders.Org = config.LoadOrganizationConfig
		}
		if loaders.Global == nil {
			loaders.Global = config.LoadGlobalConfig
		}
		if loaders.Repo == nil {
			loaders.Repo = config.LoadRepoConfig
		}
		if loaders.Local == nil {
			loaders.Local = config.LoadLocalConfig
		}
		var errs []error
		orgCfg, err := loaders.Org()
		if err != nil {
			errs = append(errs, err)
		}
		globalCfg, err := loaders.Global()
		if err != nil {
			errs = append(errs, err)
		}
		repoCfg, err := loaders.Repo()
		if err != nil {
			errs = append(errs, err)
		}
		localCfg, err := loaders.Local()
		if err != nil {
			errs = append(errs, err)
		}
		ec = config.EffectiveConfig{
			Organization: config.LayerResult{Source: config.Organization, Path: opts.EffectiveOpts.OrganizationPath, Config: orgCfg},
			User:         config.LayerResult{Source: config.UserPersonal, Path: opts.EffectiveOpts.GlobalPath, Config: globalCfg},
			Repo:         config.LayerResult{Source: config.RepoCommitted, Path: opts.EffectiveOpts.RepoPath, Config: repoCfg},
			LocalLayer:   config.LayerResult{Source: config.RepoPersonal, Path: opts.EffectiveOpts.LocalPath, Local: localCfg},
			Local:        localCfg,
			Errors:       errs,
		}
		// Machine Place IDs are only syntactically checked by per-layer loaders.
		// Resolve them against all declared profiles before using the config.
		needsPlaceIntent := (orgCfg != nil && len(orgCfg.PlaceTargets) > 0) ||
			(globalCfg != nil && len(globalCfg.PlaceTargets) > 0)
		if (len(ec.Errors) == 0 && needsPlaceIntent) || (loadMode != ConfigLoadStrict && NeedsLockBootstrap(ec.Errors)) {
			ec, transientOrganizationMarketplaceLock = loadEffectiveForResolve()
		}
	} else {
		ec, transientOrganizationMarketplaceLock = loadEffectiveForResolve()
	}

	result.Diagnostics = ec.Diagnostics
	result.Warnings = ec.Warnings
	result.OrgCfg = ec.Organization.Config
	result.GlobalCfg = ec.User.Config
	result.RepoCfg = ec.Repo.Config
	result.LocalCfg = ec.Local
	result.Managed = ec.Managed

	config.LogManagedDiagnostics(ec.Diagnostics)

	var ignoredBlocked bool
	if opts.IgnoreBlockedRegistries {
		ec.Errors, ignoredBlocked = filterBlockedRegistryErrors(ec.Errors)
	}

	for _, err := range ec.Errors {
		slog.Error("effective config error", "error", err)
	}

	if len(ec.Errors) > 0 {
		result.ConfigErrors = ec.Errors
		result.Errors = ec.Errors
		return result, releaseExactLease
	}
	if opts.EnablePlaceSync {
		result.placeEvidence = deployedEvidence
	}
	if opts.EnablePlaceSync && len(ec.PlaceTargets) > 0 {
		if !deployedEvidenceCaptured {
			err := fmt.Errorf("deployed place lock evidence was not captured")
			result.ConfigErrors = []error{err}
			result.Errors = []error{err}
			return result, releaseExactLease
		}
		result.placeTargets = append([]string(nil), ec.PlaceTargets...)
		result.placeProfileReader = deployedPlaceProfileReader(deployedIntent, deployedEvidence, ec.Merged, marketplace.DefaultCache())
		result.placeProfileSelector = deployedPlaceProfileSelector(deployedIntent, deployedEvidence, ec.Merged, marketplace.DefaultCache())
		if opts.MarketplaceSourceFilter == nil &&
			effectiveOpts.FileOverlays == nil &&
			transientOrganizationMarketplaceLock == transientOrganizationMarketplaceLockUnused {
			reads, err := deployedPolicyReadAssertions(deployedIntent, deployedEvidence)
			if err != nil {
				slog.Debug("could not capture deployed place selection reads", "error", err)
			} else {
				result.placeSelectionReads = reads
				if len(reads) > 0 {
					result.placePreapprovals = deployedIntent.Layers[config.Organization].PlacePreapprovals()
				}
			}
		}
	}
	if opts.Gitignore {
		EnsureLocalConfigGitignored(opts.Workspace.LocalConfigDir())
	}

	result.TargetHarnesses, result.TargetHarnessSource = targetHarnessSetFromEC(ec)
	result.MachineTargetHarnesses, result.MachineTargetHarnessSource = machineTargetHarnessSetFromEC(ec, result.TargetHarnesses, result.TargetHarnessSource)

	if opts.RequireTargetSet && len(result.TargetHarnesses) == 0 && result.TargetHarnessSource == config.SourceUnset {
		result.Errors = []error{&TargetHarnessSetMissingError{}}
		return result, releaseExactLease
	}

	var mergedCfg *config.Config
	if ec.Merged != nil {
		// LoadEffective already merged the layers and validated the
		// registry URLs against the resolved allowlist.
		mergedCfg = ec.Merged
	} else {
		// Custom loaders bypass LoadEffective, so we still need to
		// merge the layers and enforce the allowlist here.
		layers := make([]config.Layer, 0, 4)
		if result.OrgCfg != nil {
			src := ec.Organization.Source
			if src == config.SourceUnset {
				src = config.Organization
			}
			layers = append(layers, config.Layer{Source: src, Config: result.OrgCfg})
		}
		if result.GlobalCfg != nil {
			layers = append(layers, config.Layer{Source: config.UserPersonal, Config: result.GlobalCfg})
		}
		if result.RepoCfg != nil {
			layers = append(layers, config.Layer{Source: config.RepoCommitted, Config: result.RepoCfg})
		}
		if l := config.LocalConfigAsLayer(result.LocalCfg); l != nil {
			layers = append(layers, *l)
		}
		mergedCfg = config.MergeLayers(layers)

		// Enforce registry URL allowlist before any network fetch. The allowlist
		// is resolved from the effective configuration layers; omission permits all
		// remote origins and an explicit empty list denies all remote origins.
		var effectiveAllowlist []string
		if mergedCfg.AllowedRegistries != nil {
			effectiveAllowlist = *mergedCfg.AllowedRegistries
		}
		if err := config.ValidateRegistryURLs(mergedCfg.Registries, effectiveAllowlist); err != nil {
			ec.Errors = append(ec.Errors, err)
			if opts.IgnoreBlockedRegistries {
				ec.Errors, ignoredBlocked = filterBlockedRegistryErrors(ec.Errors)
			}
			if len(ec.Errors) > 0 {
				result.ConfigErrors = ec.Errors
				result.Errors = ec.Errors
				return result, releaseExactLease
			}
		}
	}
	result.MergedCfg = mergedCfg
	if ignoredBlocked {
		opts.Offline = true
		opts.CatalogMode = catalog.LoadModeInspect
		slog.Debug("blocked-registry removal resolves cached inputs without fetching")
	}
	if opts.Offline && mergedCfg != nil && len(mergedCfg.Marketplaces) > 0 {
		result.Warnings = append(result.Warnings, errors.New("offline Marketplace sync cannot observe newer revocations; cached revocation metadata is used"))
	}
	materializationModes, modeErr := config.ResolveMaterializationModes(result.GlobalCfg, result.RepoCfg, result.LocalCfg)
	if modeErr != nil {
		result.ConfigErrors = append(result.ConfigErrors, modeErr)
		result.Errors = append(result.Errors, modeErr)
		return result, releaseExactLease
	}
	result.MaterializationModes = materializationModes
	if provisionalReady != nil && mergedCfg != nil && !provisionalEmitted {
		provisionalReady(mergedCfg, ec.Local)
	}
	if opts.ConfigReady != nil && mergedCfg != nil {
		opts.ConfigReady(mergedCfg, result.TargetHarnesses)
	}
	registryCount := 0
	if mergedCfg != nil {
		registryCount = len(mergedCfg.Registries)
	}
	slog.Debug("config layers merged",
		"org", result.OrgCfg != nil,
		"user", result.GlobalCfg != nil,
		"repo", result.RepoCfg != nil,
		"local", result.LocalCfg != nil,
		"registries", registryCount,
	)

	var selectionSpan telemetry.Span
	if tel != nil {
		ctx, selectionSpan = tel.StartSpan(ctx, "agent_marketplace.pipeline.selection", nil)
	}

	catalogOpts := opts.CatalogOption
	var readOnlyView readOnlyExactView
	if opts.ReadOnlyExactLocks {
		ctx, readOnlyView = exactLockViewWithContext(ctx, ec, opts.AllowMissingReadOnlyLocks)
		previousRelease := releaseExactLease
		releaseExactLease = func() {
			readOnlyView.release()
			previousRelease()
		}
		catalogOpts = append(catalogOpts, readOnlyView.catalogOption)
		result.LockMetadata = readOnlyView.gitMetadata
		result.Warnings = append(result.Warnings, readOnlyView.warnings...)
	}
	if opts.Workspace.LocalConfigDir() != opts.Workspace.RepoRoot() {
		catalogOpts = append(catalogOpts, catalog.WithLocalConfigDir(opts.Workspace.LocalConfigDir()))
	}
	ObservePhase(ctx, PhaseResolve)
	catalogConfig := mergedCfg
	var placeOnlyRegistries []config.RegistryEntry
	if mergedCfg != nil && opts.EnablePlaceSync {
		filtered := *mergedCfg
		filtered.Registries = slices.DeleteFunc(slices.Clone(mergedCfg.Registries), func(entry config.RegistryEntry) bool {
			if entry.V4PlaceOnly {
				placeOnlyRegistries = append(placeOnlyRegistries, entry)
				return true
			}
			return false
		})
		catalogConfig = &filtered
	}
	loadResult := catalog.LoadRegistriesWithContext(ctx, catalogConfig, opts.Workspace.RepoRoot(), opts.CatalogMode, catalogOpts...)
	result.CatalogLoad = loadResult
	result.CatalogErrors = loadResult.Errors
	slog.Debug("catalogs loaded", "catalogs", len(loadResult.Catalogs), "errors", len(loadResult.Errors))
	// Overlap warnings are soft; don't add them to the hard error list.
	var errs []error
	for _, err := range loadResult.Errors {
		if !catalog.IsOverlapWarning(err) {
			errs = append(errs, err)
		}
	}

	loadedCfg := loadResult.Config
	if loadedCfg != nil && len(placeOnlyRegistries) > 0 {
		loadedCfg.Registries = append(loadedCfg.Registries, placeOnlyRegistries...)
	}

	// Malformed resources are dropped from Entries by the ingesters, so the
	// resolver needs them separately to tell "failed validation" apart from
	// "removed upstream" for a selection it cannot find.
	mpMode := marketplaceResolveMode(opts.CatalogMode, opts.Offline)
	if opts.MarketplaceMode != nil && !opts.Offline {
		mpMode = *opts.MarketplaceMode
	}
	if opts.Offline {
		if opts.MarketplaceMode != nil && mpMode != resolver.MarketplaceResolveModeCachedNoFetch {
			slog.Debug("offline Marketplace resolution overrides explicit mode", "requested_mode", mpMode, "effective_mode", resolver.MarketplaceResolveModeCachedNoFetch)
		}
		mpMode = resolver.MarketplaceResolveModeCachedNoFetch
	}
	marketplaceResolver := marketplace.NewResolver()
	marketplaceResolver.LockEvidenceStrict = opts.MarketplaceLockEvidenceStrict
	marketplaceResolver.ReportArchiveEvidenceDrift = opts.MarketplaceReportArchiveEvidenceDrift
	marketplaceResolver.KeepRemovedPinsFromCache = opts.KeepRemovedMarketplacePinsFromCache
	marketplaceResolver.Verified = opts.verifiedMarketplaceRevisions
	// Keep the effective registry origin policy on the Marketplace resolver as
	// well as on the loaded config. PrepareLocator uses the resolver directly,
	// while normal sync passes the loaded config through the generic resolver.
	if mergedCfg != nil && mergedCfg.AllowedRegistries != nil {
		marketplaceResolver.AllowedRegistries = *mergedCfg.AllowedRegistries
	}
	var mpResolver resolver.MarketplaceResolver = marketplaceResolver
	if transientOrganizationMarketplaceLock != transientOrganizationMarketplaceLockUnused && mpMode != resolver.MarketplaceResolveModeInspect {
		mpResolver = transientOrganizationMarketplaceResolver{delegate: marketplaceResolver}
	}
	marketplaceCfg, placeConfig := loadedCfg, loadedCfg
	if loadedCfg != nil && (opts.EnablePlaceSync || opts.MarketplaceSourceFilter != nil) {
		marketplaceCfg, placeConfig = marketplaceConfigViews(loadedCfg, opts.EnablePlaceSync, opts.MarketplaceSourceFilter)
	}
	if opts.CatalogMode == catalog.LoadModeInspect && mpMode == resolver.MarketplaceResolveModeInspect && loadedCfg != nil {
		inspectCfg := loadedCfg
		if opts.EnablePlaceSync {
			inspectCfg = marketplaceCfg
		}
		inspection := marketplaceResolver.Inspect(ctx, inspectCfg, resolver.UnionTargetHarnesses(result.TargetHarnesses, result.MachineTargetHarnesses), mpMode)
		result.MarketplaceStatuses = inspection.Pins
		result.MarketplaceInspection = &inspection
		mpResolver = inspection
		if opts.MarketplaceArtifactsFromCache {
			// The read-only commands need the same desired set sync computes,
			// from the verified local cache only. The transient organization
			// wrapper is applied whenever the transient organization lock is
			// in use — it forces organization entries to CachedNoFetch — so
			// organization selections expand exactly as in sync.
			var artifactDelegate resolver.MarketplaceResolver = marketplaceResolver
			if transientOrganizationMarketplaceLock != transientOrganizationMarketplaceLockUnused {
				artifactDelegate = transientOrganizationMarketplaceResolver{delegate: marketplaceResolver}
			}
			result.MarketplaceArtifactResolver = marketplaceCacheArtifactResolver{delegate: artifactDelegate, pins: inspection.Pins}
			mpResolver = result.MarketplaceArtifactResolver
		}
	}
	result.placeConfig = placeConfig
	skippedMarketplacePins := opts.marketplacePinsToSkip
	if len(opts.MarketplacePinsToSkip) > 0 {
		skippedMarketplacePins = make(map[marketplacePinIdentity]bool, len(opts.MarketplacePinsToSkip))
		for _, pin := range opts.MarketplacePinsToSkip {
			skippedMarketplacePins[marketplacePinIdentityOf(pin.Entry, pin.OldPin)] = true
		}
	}
	if len(skippedMarketplacePins) > 0 {
		mpResolver = marketplacePinSkippingResolver{delegate: mpResolver, skip: skippedMarketplacePins}
	}
	var selectedCollections []resolver.ResolvedArtifact
	resolveOptions := []resolver.ResolveOption{
		resolver.WithResources(loadResult.ResourceCatalogs),
		resolver.WithMalformed(catalog.MalformedByKey(loadResult.Catalogs)),
		resolver.WithContext(ctx),
		resolver.WithTargetHarnesses(result.TargetHarnesses),
		resolver.WithMachineTargetHarnesses(result.MachineTargetHarnesses),
		resolver.WithMarketplaceResolver(mpResolver),
		resolver.WithMarketplaceResolveMode(mpMode),
		resolver.WithMarketplaceRevocationPolicy(opts.MarketplaceRevocationPolicy),
		resolver.WithSelectedCollections(&selectedCollections),
		resolver.WithImpliedPreview(&result.ImpliedPreview),
	}
	resolved, resolveErrs, pluginPlan := resolver.ResolveWithPluginSelectionPlan(
		marketplaceCfg, catalog.EntriesByKey(loadResult.Catalogs), result.LocalCfg, resolveOptions...,
	)
	for i := range resolved {
		if resolved[i].Kind != ir.KindPlugin {
			continue
		}
		for _, metadata := range result.LockMetadata {
			if metadata.Matches(resolved[i].Source, resolved[i].RegistryURL, resolved[i].Ref) {
				resolved[i].SourceRevision = metadata.Commit
				break
			}
		}
	}
	var externalSnapshotReleases []func()
	resolved = resolveExternalPluginPackages(ctx, resolved, pluginPlan, result.LockMetadata, func(release func()) {
		if release != nil {
			externalSnapshotReleases = append(externalSnapshotReleases, release)
		}
	})
	if len(externalSnapshotReleases) > 0 {
		previousRelease := releaseExactLease
		releaseExactLease = func() {
			for i := len(externalSnapshotReleases) - 1; i >= 0; i-- {
				externalSnapshotReleases[i]()
			}
			previousRelease()
		}
	}
	result.PluginPlan = pluginPlan
	result.LoadedCfg = loadedCfg
	result.Resolved = resolved
	result.SelectedCollections = append(selectedCollections, marketplaceSelectedCollections(marketplaceCfg)...)
	result.ResolveErrors = append(resolveErrs, readOnlyView.errors...)
	slog.Debug("resources resolved", "resolved", len(resolved), "errors", len(result.ResolveErrors))
	for _, resolveErr := range result.ResolveErrors {
		if opts.Offline && (resolver.IsSoftSelectedNotFound(resolveErr) || resolver.IsSoftSelectedMalformed(resolveErr)) {
			errs = append(errs, resolveErr)
			continue
		}
		if resolver.IsWarning(resolveErr) || IsMarketplaceCacheMetadataMissingWarning(resolveErr) {
			continue
		}
		if resolver.IsSoftSelectedNotFound(resolveErr) || resolver.IsSoftSelectedMalformed(resolveErr) {
			continue
		}
		errs = append(errs, resolveErr)
	}
	if selectionSpan != (telemetry.Span{}) {
		selectionSpan.SetAttributes(selectionAttrs(result))
		selectionSpan.End()
	}
	result.Errors = errs
	return result, releaseExactLease
}

func resolveExternalPluginPackages(ctx context.Context, artifacts []resolver.ResolvedArtifact, plan catalog.PluginSelectionPlan, metadata []LockMetadata, keepRelease func(func())) []resolver.ResolvedArtifact {
	snapshots := make(map[string]string)
	for i := range artifacts {
		artifact := &artifacts[i]
		if artifact.Kind != ir.KindPlugin || artifact.Plugin == nil || artifact.Plugin.Source.Kind != "git" {
			continue
		}
		planned, ok := plannedExternalPlugin(plan, *artifact)
		if !ok {
			setExternalPluginRefusal(artifact, diag.CodePluginDeliveryPending, diag.SeverityWarning,
				"plugin member selection plan is unavailable")
			continue
		}
		source := artifact.Plugin.Source
		ref := source.Ref
		if ref == "" {
			ref = "HEAD"
		}
		rootPath := source.Subdirectory
		if rootPath == "" {
			rootPath = "."
		}
		locked, ok := externalPluginLockMetadata(metadata, artifact.Source, source.URL, ref, rootPath)
		if !ok || !locked.SnapshotAvailable {
			setExternalPluginRefusal(artifact, diag.CodePluginDeliveryExternalUnavailable, diag.SeverityError,
				"the locked external plugin snapshot is unavailable")
			continue
		}
		oid, err := cache.ParseGitOID(locked.Commit)
		if err != nil {
			setExternalPluginRefusal(artifact, diag.CodePluginDeliveryExternalUnavailable, diag.SeverityError,
				"the locked external plugin snapshot is unavailable")
			continue
		}
		snapshotKey := locked.URL + "\x00" + oid.String() + "\x00" + rootPath
		snapshot, found := snapshots[snapshotKey]
		if !found {
			var release func()
			snapshot, release, err = cache.LeaseExactGitReadOnlyWithRootContext(ctx, locked.URL, oid, rootPath)
			if err != nil {
				setExternalPluginRefusal(artifact, diag.CodePluginDeliveryExternalUnavailable, diag.SeverityError,
					"the locked external plugin snapshot is unavailable")
				continue
			}
			snapshots[snapshotKey] = snapshot
			keepRelease(release)
		}
		packageRoot, err := lockedExternalPluginPackageRoot(snapshot, source.Subdirectory)
		if err != nil {
			setExternalPluginRefusal(artifact, diag.CodePluginDeliveryExternalUnavailable, diag.SeverityError,
				"the locked external plugin package is unavailable")
			continue
		}
		plugin, _, err := plugindecode.DecodeEntry(packageRoot, planned.Source.Format, plugindecode.CatalogEntry{
			Name:    planned.Name,
			Strict:  planned.Entry.Plugin.Strict,
			Overlay: planned.Entry.Plugin.Overlay,
		})
		if err != nil || plugin == nil || !packageRootMatches(packageRoot, plugin.Files) {
			setExternalPluginRefusal(artifact, diag.CodePluginDeliveryExternalUnavailable, diag.SeverityError,
				"the locked external plugin package is unavailable")
			continue
		}
		artifact.Resource = plugin
		artifact.PackageRoot = packageRoot
		artifact.SourceRevision = locked.Commit
	}
	return artifacts
}

func plannedExternalPlugin(plan catalog.PluginSelectionPlan, artifact resolver.ResolvedArtifact) (catalog.PlannedPlugin, bool) {
	for _, planned := range plan.Plugins {
		if planned.Name != artifact.Name || planned.Layer != artifact.Source ||
			planned.Source.CatalogKey != artifact.CatalogKey ||
			planned.Entry.Plugin == nil || artifact.Plugin == nil ||
			planned.Entry.Plugin.DefinitionDigest != artifact.Plugin.DefinitionDigest {
			continue
		}
		return planned, true
	}
	return catalog.PlannedPlugin{}, false
}

func externalPluginLockMetadata(metadata []LockMetadata, source config.Source, url, ref, rootPath string) (LockMetadata, bool) {
	var found LockMetadata
	matched := false
	for _, candidate := range metadata {
		if !candidate.MatchesExternal(source, url, ref, rootPath) {
			continue
		}
		if matched && candidate.Commit != found.Commit {
			return LockMetadata{}, false
		}
		found = candidate
		matched = true
	}
	return found, matched
}

func setExternalPluginRefusal(artifact *resolver.ResolvedArtifact, code string, severity diag.Severity, message string) {
	plugin := *artifact.Plugin
	plugin.Refusal = &diag.Diagnostic{
		Code: code, Severity: severity, Resource: "plugin/" + artifact.Name, Message: message,
	}
	artifact.Plugin = &plugin
	artifact.Resource = nil
	artifact.PackageRoot = ""
}

func lockedExternalPluginPackageRoot(snapshot, subdirectory string) (string, error) {
	relative := filepath.Clean(filepath.FromSlash(subdirectory))
	if filepath.IsAbs(relative) {
		return "", fmt.Errorf("external plugin root is not relative")
	}
	root := filepath.Join(snapshot, relative)
	cleanRoot := filepath.Clean(root)
	rel, err := filepath.Rel(snapshot, cleanRoot)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("external plugin root escapes its snapshot")
	}
	current := snapshot
	parts := strings.Split(rel, string(os.PathSeparator))
	for i, part := range parts {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 || i < len(parts)-1 && !info.IsDir() {
			return "", fmt.Errorf("external plugin root contains an unsafe path component")
		}
	}
	info, err := os.Lstat(cleanRoot)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("external plugin root is not a real directory")
	}
	return cleanRoot, nil
}

func marketplaceResolveMode(mode catalog.LoadMode, offline bool) resolver.MarketplaceResolveMode {
	if offline {
		return resolver.MarketplaceResolveModeCachedNoFetch
	}
	switch mode {
	case catalog.LoadModeRefresh:
		return resolver.MarketplaceResolveModeRefresh
	case catalog.LoadModeInspect:
		return resolver.MarketplaceResolveModeInspect
	case catalog.LoadModeCachedNoFetch:
		return resolver.MarketplaceResolveModeCachedNoFetch
	default:
		return resolver.MarketplaceResolveModeCached
	}
}

func Sync(ctx context.Context, opts ResolveOptions) SyncResult {
	start := time.Now()
	if !opts.Offline {
		if opts.CatalogMode != catalog.LoadModeCached {
			opts.CatalogMode = catalog.LoadModeRefresh
		}
		opts.Gitignore = true
	}
	slog.Debug("pipeline sync start", "repo_root", opts.Workspace.RepoRoot(), "catalog_mode", opts.CatalogMode, "offline", opts.Offline)
	opts.RequireTargetSet = true

	tel := telemetry.TelemetryFromContext(ctx)
	var syncSpan telemetry.Span
	if tel != nil {
		ctx, syncSpan = tel.StartSpan(ctx, "agent_marketplace.pipeline.sync", nil)
	}
	var result SyncResult
	defer func() {
		written := 0
		removed := 0
		if result.Report != nil {
			for _, target := range result.Report.PerRoot {
				written += len(target.Written)
				removed += len(target.Removed)
			}
		}
		slog.Info("pipeline sync end",
			"duration_ms", time.Since(start).Milliseconds(),
			"resolved", len(result.Resolved),
			"written", written,
			"removed", removed,
			"warnings", len(result.Warnings),
			"errors", len(result.Errors),
			"catalog_trust_errors", len(result.CatalogTrustErrors),
			"materialize_errors", len(result.MaterializeErrors),
		)
		if syncSpan != (telemetry.Span{}) {
			syncSpan.SetAttributes(syncResultAttrs(result, time.Since(start)))
			syncSpan.End()
		}
	}()

	// A zero Workspace or a conflicting EffectiveOpts root override is
	// rejected before locks, config loaders, catalog access, backup, or
	// materialization; both are pre-materialization trust failures, so they
	// land in Errors and CatalogTrustErrors together. Checking the override
	// here — not only inside resolve — keeps the rejection ahead of either
	// exact-lock path, whose acquisition can write reconciled lockfiles.
	if err := opts.Workspace.validate(); err != nil {
		result.Errors = []error{err}
		result.CatalogTrustErrors = []error{err}
		return result
	}
	if err := checkEffectiveOptsRoots(opts.EffectiveOpts, opts.Workspace); err != nil {
		result.Errors = []error{err}
		result.CatalogTrustErrors = []error{err}
		return result
	}
	if !opts.NoBackup && !opts.NoConfigBackup && opts.UserConfigSnapshot == nil {
		opts.UserConfigSnapshot = CaptureUserConfig()
	}

	var releaseExactLocks func()
	if opts.ExactLockLease != nil {
		release, err := opts.ExactLockLease(ctx)
		if err != nil {
			wrapped := fmt.Errorf("acquire and revalidate exact locks before sync: %w", err)
			result = SyncResult{ResolveResult: ResolveResult{Errors: []error{wrapped}}, MaterializeErrors: []error{wrapped}}
			return result
		}
		releaseExactLocks = release
	} else if opts.ReadOnlyExactLocks {
		release, err := cache.AcquireExactGitNamespaceReadOnlyLeaseWithContext(ctx)
		if err != nil {
			wrapped := fmt.Errorf("acquire exact cache read lease before sync: %w", err)
			result = SyncResult{ResolveResult: ResolveResult{Errors: []error{wrapped}}, MaterializeErrors: []error{wrapped}}
			return result
		}
		releaseExactLocks = release
	}
	if releaseExactLocks != nil {
		defer releaseExactLocks()
		ctx = cache.ContextWithExactGitNamespaceLease(ctx)
	}

	resolveOpts := opts
	// Sync already holds and revalidated the caller-provided lease above; do not
	// acquire a second file description when delegating to resolution.
	resolveOpts.ExactLockLease = nil
	resolved := Resolve(ctx, resolveOpts)
	result.ResolveResult = resolved
	for _, warning := range SoftWarnings(resolved) {
		if opts.Offline && (resolver.IsSoftSelectedNotFound(warning) || resolver.IsSoftSelectedMalformed(warning)) {
			continue
		}
		result.Warnings = append(result.Warnings, warning)
	}

	// The Workspace derives the materialization root once; both the
	// ancestor-exclude detection (below) and the actual materialize.Run call
	// further down consume it, so the warning root and the write root cannot
	// drift apart.
	matRoot := opts.Workspace.MaterializeRoot()
	targets := resolved.TargetHarnesses
	result.Warnings = append(result.Warnings, detectAncestorMaterializedExcludes(
		matRoot,
		opts.Workspace.RepoRoot(),
		targets,
		skillExcludesFromLocal(resolved.LocalCfg),
		resolved.Resolved,
	)...)

	if len(resolved.Errors) > 0 {
		filteredErrors := make([]error, 0, len(resolved.Errors))
		for _, err := range resolved.Errors {
			if resolver.IsNameCollision(err) {
				continue
			}
			if !opts.Offline && resolver.IsSoftSelectedNotFound(err) {
				continue
			}
			if !opts.Offline && resolver.IsSoftSelectedMalformed(err) {
				continue
			}
			filteredErrors = append(filteredErrors, err)
		}
		result.Errors = filteredErrors
	}

	// Everything hard that is known at this point predates materialization, so
	// it is exactly the set that makes the catalog untrustworthy. Recording it
	// here — instead of re-deriving the config/catalog/resolve filters in a
	// second place — is what keeps the category honest as those filters change.
	// The copy keeps it independent of the appends below.
	result.CatalogTrustErrors = append([]error(nil), result.Errors...)

	if len(result.Errors) > 0 {
		return result
	}
	if opts.marketplaceInstall != nil {
		if err := checkResolvedMarketplaceInstallCollision(resolved.Resolved, opts.marketplaceInstall, opts.marketplaceInstallSource); err != nil {
			slog.Warn("Marketplace install refused after dependency resolution", "error", err)
			result.addMaterializeError(err)
			return result
		}
	}
	if opts.EnablePlaceSync {
		placeResult, err := syncDeployedPlace(ctx, resolved, opts.Offline, opts.Workspace.RepoRoot())
		result.PlaceSync = placeResult
		result.Warnings = append(result.Warnings, placeResult.Skipped...)
		result.Warnings = append(result.Warnings, placeResult.AggregateWarnings...)
		result.Warnings = append(result.Warnings, placeResult.RequirementWarnings...)
		result.Warnings = append(result.Warnings, placeResult.VerificationWarnings...)
		cededTargets := make([]string, 0, len(placeResult.Ceded))
		for targetID := range placeResult.Ceded {
			cededTargets = append(cededTargets, targetID)
		}
		slices.Sort(cededTargets)
		for _, targetID := range cededTargets {
			for _, filePath := range placeResult.Ceded[targetID] {
				result.Warnings = append(result.Warnings, fmt.Errorf(
					"target.place.ceded: target %s released ownership of %s without removing it",
					targetID, filePath,
				))
			}
		}
		if err != nil {
			result.addMaterializeError(fmt.Errorf("sync deployed place targets: %w", err))
			return result
		}
	}

	if !opts.NoBackup {
		backupCfg, err := resolved.MergedCfg.ToBackupConfig()
		if err != nil {
			result.addMaterializeError(err)
			return result
		}
		if backupCfg.Enabled {
			bCfg := backup.Config{
				Enabled:   backupCfg.Enabled,
				MaxDays:   backupCfg.MaxDays,
				MaxPerDay: backupCfg.MaxPerDay,
			}
			managed := CollectManagedPaths(resolved.Resolved)
			codexPartitions, codexErr := CollectCodexBackupPartitions(resolved.Resolved)
			if codexErr != nil {
				result.addMaterializeError(fmt.Errorf("backup: %w", codexErr))
				return result
			}
			if len(managed) > 0 || len(codexPartitions) > 0 {
				var backupSpan telemetry.Span
				if tel != nil {
					_, backupSpan = tel.StartSpan(ctx, "agent_marketplace.pipeline.backup", map[string]string{
						"target.count":          strconv.Itoa(len(managed)),
						"codex.partition.count": strconv.Itoa(len(codexPartitions)),
					})
				}
				slog.Debug("creating harness backups", "targets", len(managed), "codex_partitions", len(codexPartitions))
				if err := backup.Create(managed); err != nil {
					if backupSpan != (telemetry.Span{}) {
						backupSpan.SetAttributes(map[string]string{"error": "true"})
						backupSpan.End()
					}
					result.addMaterializeError(fmt.Errorf("backup: %w", err))
					return result
				}
				if len(codexPartitions) > 0 {
					if _, err := backup.CreateCodexSet(codexPartitions); err != nil {
						if backupSpan != (telemetry.Span{}) {
							backupSpan.SetAttributes(map[string]string{"error": "true"})
							backupSpan.End()
						}
						result.addMaterializeError(fmt.Errorf("backup: %w", err))
						return result
					}
				}
				if !opts.NoConfigBackup && opts.UserConfigSnapshot != nil {
					if _, err := opts.UserConfigSnapshot.WriteArchive(); err != nil {
						if backupSpan != (telemetry.Span{}) {
							backupSpan.SetAttributes(map[string]string{"error": "true"})
							backupSpan.End()
						}
						result.addMaterializeError(fmt.Errorf("backup %s: %w", backup.ConfigArchiveTarget, err))
						return result
					}
				}
				slog.Debug("rotating harness backups", "max_days", bCfg.MaxDays, "max_per_day", bCfg.MaxPerDay)
				if err := backup.Rotate(bCfg); err != nil {
					if backupSpan != (telemetry.Span{}) {
						backupSpan.SetAttributes(map[string]string{"error": "true"})
						backupSpan.End()
					}
					result.addMaterializeError(fmt.Errorf("backup rotate: %w", err))
					return result
				}
				if backupSpan != (telemetry.Span{}) {
					backupSpan.End()
				}
			}
		}
	}

	ObservePhase(ctx, PhaseMaterialize)

	if hook, ok := ctx.Value(syncPhaseHookContextKey{}).(func(string)); ok {
		hook("before-materialization")
	}

	var materializeSpan telemetry.Span
	if tel != nil {
		ctx, materializeSpan = tel.StartSpan(ctx, "agent_marketplace.pipeline.materialization", map[string]string{
			"target.count":   strconv.Itoa(len(targets)),
			"resolved.count": strconv.Itoa(len(resolved.Resolved)),
		})
	}
	deliverable, pending := DeliverableArtifacts(resolved.Resolved, resolved.PluginPlan)
	result.PluginDeliveries = pluginDeliveryChoices(deliverable)
	for _, issue := range pending {
		var diagnostic interface{ DiagnosticSeverity() diag.Severity }
		if errors.As(issue, &diagnostic) && diagnostic.DiagnosticSeverity() == diag.SeverityError {
			result.addMaterializeError(issue)
		} else {
			result.Warnings = append(result.Warnings, issue)
		}
	}
	materializeOptions := []materialize.RunOption{materialize.WithMaterializationModes(resolved.MaterializationModes), materialize.WithImpliedPreview(resolved.ImpliedPreview)}
	if len(opts.retainedMarketplacePins) > 0 {
		pins := slices.Clone(opts.retainedMarketplacePins)
		for i := range pins {
			targets := resolved.TargetHarnesses
			if pins[i].Source.IsMachineScope() {
				targets = resolved.MachineTargetHarnesses
			}
			pins[i].Targets = resolver.HarnessTargets(targets)
		}
		materializeOptions = append(materializeOptions, materialize.WithRetainedMarketplacePins(pins))
	}
	if len(resolved.ConfigErrors) == 0 && len(resolved.CatalogErrors) == 0 {
		materializeOptions = append(materializeOptions, materialize.WithPluginStateReconciliation())
	}
	report, err := materialize.Run(ctx, matRoot, deliverable, materializeOptions...)
	if materializeSpan != (telemetry.Span{}) {
		materializeSpan.SetAttributes(materializationResultAttrs(report, err))
		materializeSpan.End()
	}
	if report != nil {
		result.Report = report
		slog.Debug("materialization report received", "targets", len(report.PerRoot), "diagnostics", len(report.Diags))
		for _, d := range report.Diags {
			// Both severities are promoted through the SAME type so an error
			// keeps the resource, source location and hint that a warning has
			// always kept (bead agent-marketplace-oc2r).
			switch d.Severity {
			case diag.SeverityError:
				slog.Warn("materialize diagnostic promoted to error",
					"code", d.Code, "resource", d.Resource,
					"source_file", d.Source.File, "source_line", d.Source.Line)
				result.addMaterializeError(newDiagIssue(d))
			case diag.SeverityWarning:
				result.Warnings = append(result.Warnings, newDiagIssue(d))
			}
		}
	}
	if err != nil {
		result.addMaterializeError(err)
	}
	return result
}

func DeliverableArtifacts(resolved []resolver.ResolvedArtifact, plan catalog.PluginSelectionPlan) ([]resolver.ResolvedArtifact, []error) {
	deliverable := make([]resolver.ResolvedArtifact, 0, len(resolved))
	var pending []error
	for _, artifact := range resolved {
		if artifact.Kind != ir.KindPlugin {
			deliverable = append(deliverable, artifact)
			continue
		}
		if artifact.Plugin != nil && artifact.Plugin.Source.Kind == "git" && artifact.Plugin.Refusal != nil {
			diagnostic := *artifact.Plugin.Refusal
			diagnostic.Resource = "plugin/" + artifact.Name
			pending = append(pending, newDiagIssue(diagnostic))
			if diagnostic.Severity == diag.SeverityError {
				marker := artifact
				marker.PluginPackage = &resolver.PluginPackage{
					Name: artifact.Name, SourceRevision: artifact.SourceRevision,
					CatalogFingerprint: artifact.Plugin.DefinitionDigest, Scope: artifact.Source.String(),
					GenerationError: "locked external plugin package is unavailable",
				}
				marker.Resource = &ir.Plugin{}
				deliverable = append(deliverable, marker)
			}
			continue
		}
		delivery := "auto"
		if artifact.Selection != nil && artifact.Selection.Delivery != "" {
			delivery = artifact.Selection.Delivery
		}
		if artifact.Unresolved || artifact.Resource == nil {
			continue
		}
		plugin, ok := artifact.Resource.(*ir.Plugin)
		if !ok {
			continue
		}
		targets := resolver.HarnessTargets(artifact.Harnesses)
		deliveries := make(map[hcc.Target]PluginDeliveryResolution, len(targets))
		scope := ScopeRepo
		if artifact.Source.IsMachineScope() {
			scope = ScopeUser
		}
		for _, target := range targets {
			resolution := ResolvePluginDelivery(delivery, plugin.Format, target, scope)
			if resolution.Diagnostic != nil {
				diagnostic := *resolution.Diagnostic
				diagnostic.Resource = "plugin/" + artifact.Name
				pending = append(pending, newDiagIssue(diagnostic))
				continue
			}
			deliveries[target] = resolution
		}
		if len(deliveries) == 0 {
			continue
		}
		packageRoot, err := pluginPackageRoot(artifact, plugin)
		if err != nil {
			pending = append(pending, newDiagIssue(diag.Diagnostic{
				Code:     diag.CodePluginGenerationPublish,
				Severity: diag.SeverityError,
				Resource: "plugin/" + artifact.Name,
				Message:  "plugin package root could not be resolved safely",
			}))
			continue
		}
		members, foundPlan, authoredExclusions := plannedPluginMemberKeys(plan, artifact, plugin)
		if !foundPlan {
			pending = append(pending, newDiagIssue(diag.Diagnostic{
				Code:     diag.CodePluginDeliveryPending,
				Severity: diag.SeverityWarning,
				Resource: "plugin/" + artifact.Name,
				Message:  "plugin member selection plan is unavailable",
			}))
			continue
		}
		if artifact.Plugin != nil && artifact.Plugin.Source.Kind == "git" {
			members = externalPluginMemberKeys(plugin, authoredExclusions)
		}
		decodeFailures, decodeKinds := pluginDecodeFailures(plugin, authoredExclusions)
		excluded := make([]string, 0)
		for _, member := range plugin.Members {
			if !members[member.Key()] {
				excluded = append(excluded, member.Key())
			}
		}
		excluded = append(excluded, authoredExclusions...)
		slices.Sort(excluded)
		excluded = slices.Compact(excluded)
		fingerprint := plugin.Format
		if artifact.Plugin != nil && artifact.Plugin.DefinitionDigest != "" {
			fingerprint = artifact.Plugin.DefinitionDigest
		}
		basePackage := resolver.PluginPackage{
			Name:               plugin.Name(),
			SourceRevision:     artifact.SourceRevision,
			PackageRoot:        packageRoot,
			CatalogFingerprint: fingerprint,
			Scope:              artifact.Source.String(),
			Exclusions:         append([]string(nil), excluded...),
			DecodeFailures:     decodeFailures,
			DecodeKinds:        decodeKinds,
			Package:            plugin,
		}
		added := make(map[hcc.Target]bool, len(targets))
		for _, target := range targets {
			resolution, ok := deliveries[target]
			if !ok {
				continue
			}
			pluginPackage := basePackage
			pluginPackage.Delivery = resolution.Delivery
			pluginPackage.NativeRefresh = resolution.Refresh
			for _, member := range plugin.Members {
				if !members[member.Key()] || member.Resource == nil {
					continue
				}
				memberPath := pluginMemberSourcePath(packageRoot, compile.SourceOf(member.Resource).File, plugin.Files)
				memberRelPath, _ := filepath.Rel(packageRoot, memberPath)
				memberArtifact := artifact
				memberArtifact.Harnesses = []hcc.Target{target}
				memberArtifact.Kind = member.Resource.Kind()
				memberArtifact.Name = member.Resource.Name()
				memberArtifact.Resource = member.Resource
				memberArtifact.Path = memberPath
				memberArtifact.Plugin = nil
				if artifact.Selection != nil {
					selection := *artifact.Selection
					selection.Delivery = resolution.Delivery
					memberArtifact.Selection = &selection
				} else {
					memberArtifact.Selection = nil
				}
				memberPackage := pluginPackage
				memberPackage.MemberPath = filepath.ToSlash(memberRelPath)
				memberArtifact.PluginPackage = &memberPackage
				memberArtifact.InstalledName = plugin.Name() + "-" + member.Resource.Name()
				deliverable = append(deliverable, memberArtifact)
				added[target] = true
			}
		}
		if len(decodeFailures) > 0 || plugin.HasDependencies() {
			for _, target := range targets {
				if added[target] {
					continue
				}
				resolution, ok := deliveries[target]
				if !ok {
					continue
				}
				marker := artifact
				marker.Harnesses = []hcc.Target{target}
				markerPackage := basePackage
				markerPackage.Delivery = resolution.Delivery
				markerPackage.NativeRefresh = resolution.Refresh
				marker.PluginPackage = &markerPackage
				deliverable = append(deliverable, marker)
			}
		}
	}
	return deliverable, pending
}

func pluginDeliveryChoices(artifacts []resolver.ResolvedArtifact) []PluginDeliveryChoice {
	seen := make(map[string]bool)
	var choices []PluginDeliveryChoice
	for _, artifact := range artifacts {
		if artifact.Kind == ir.KindPlugin || artifact.PluginPackage == nil || artifact.PluginPackage.Delivery == "" {
			continue
		}
		for _, target := range resolver.HarnessTargets(artifact.Harnesses) {
			key := strings.Join([]string{artifact.PluginPackage.Name, string(target), artifact.PluginPackage.Delivery}, "\x00")
			if seen[key] {
				continue
			}
			seen[key] = true
			choices = append(choices, PluginDeliveryChoice{
				Plugin: artifact.PluginPackage.Name, Target: string(target), Delivery: artifact.PluginPackage.Delivery,
			})
		}
	}
	slices.SortFunc(choices, func(a, b PluginDeliveryChoice) int {
		if a.Plugin != b.Plugin {
			return strings.Compare(a.Plugin, b.Plugin)
		}
		if a.Target != b.Target {
			return strings.Compare(a.Target, b.Target)
		}
		return strings.Compare(a.Delivery, b.Delivery)
	})
	return choices
}

func plannedPluginMemberKeys(plan catalog.PluginSelectionPlan, artifact resolver.ResolvedArtifact, plugin *ir.Plugin) (map[string]bool, bool, []string) {
	keys := map[string]bool{}
	if artifact.IsMarketplace {
		if artifact.Selection == nil {
			return externalPluginMemberKeys(plugin, nil), true, nil
		}
		for _, member := range artifact.Selection.Members {
			keys[member.Key()] = true
		}
		return keys, true, artifact.Selection.Exclusions
	}
	found := false
	var exclusions []string
	for _, planned := range plan.Plugins {
		if planned.Name != artifact.Name || planned.Layer != artifact.Source {
			continue
		}
		if filepath.Clean(planned.Entry.Path) != filepath.Clean(artifact.Path) {
			continue
		}
		found = true
		for _, key := range planned.Members {
			keys[key] = true
		}
		exclusions = append(exclusions, planned.Exclusions...)
	}
	slices.Sort(exclusions)
	exclusions = slices.Compact(exclusions)
	return keys, found, exclusions
}

func externalPluginMemberKeys(plugin *ir.Plugin, exclusions []string) map[string]bool {
	keys := make(map[string]bool, len(plugin.Members))
	for _, member := range plugin.Members {
		excluded := false
		for _, exclusion := range exclusions {
			if catalog.PluginMemberExclusionMatch(exclusion, member) {
				excluded = true
				break
			}
		}
		if !excluded {
			keys[member.Key()] = true
		}
	}
	return keys
}

func pluginDecodeFailures(plugin *ir.Plugin, exclusions []string) ([]string, []ir.ResourceKind) {
	if plugin == nil {
		return nil, nil
	}
	exclude := make(map[string]bool, len(exclusions))
	for _, key := range exclusions {
		exclude[key] = true
	}
	var failures []string
	var kinds []ir.ResourceKind
	add := func(name string, kind ir.ResourceKind) {
		if name == "" {
			name = kind.String() + "/unknown"
		}
		if !slices.Contains(failures, name) {
			failures = append(failures, name)
		}
		if kind != ir.KindPlugin && !slices.Contains(kinds, kind) {
			kinds = append(kinds, kind)
		}
	}
	for _, invalid := range plugin.Invalid {
		switch invalid.Kind {
		case "member":
			key, kind := invalidPluginMemberKey(invalid.Path)
			if key != "" && exclude[key] {
				continue
			}
			add(key, kind)
		case "entry":
			add("mcpserver/unknown", ir.KindMcpServer)
		case "component":
			kind := invalidPluginComponentKind(invalid.Path)
			if kind != ir.KindPlugin {
				add(kind.String()+"/component", kind)
			}
		}
	}
	slices.Sort(failures)
	slices.SortFunc(kinds, func(a, b ir.ResourceKind) int { return strings.Compare(a.String(), b.String()) })
	return failures, kinds
}

func invalidPluginMemberKey(file string) (string, ir.ResourceKind) {
	if strings.HasPrefix(path.Clean(filepath.ToSlash(file)), "hooks/") {
		return "hook/unknown", ir.KindHook
	}
	kind, name, ok := catalog.InvalidPluginMemberLocator(file)
	if !ok {
		return "", ir.KindPlugin
	}
	return kind.String() + "/" + name, kind
}

func invalidPluginComponentKind(file string) ir.ResourceKind {
	switch strings.Split(path.Clean(filepath.ToSlash(file)), "/")[0] {
	case "skills":
		return ir.KindSkill
	case "commands":
		return ir.KindCommand
	case "agents", "droids":
		return ir.KindSubagent
	case "hooks":
		return ir.KindHook
	case "mcp", "mcpServers", "mcp.json":
		return ir.KindMcpServer
	default:
		return ir.KindPlugin
	}
}

func pluginPackageRoot(artifact resolver.ResolvedArtifact, plugin *ir.Plugin) (string, error) {
	if plugin == nil {
		return "", fmt.Errorf("plugin package is unavailable")
	}
	if packageRootMatches(artifact.PackageRoot, plugin.Files) {
		return filepath.Clean(artifact.PackageRoot), nil
	}
	if artifact.Plugin != nil && artifact.Plugin.Source.Kind == "git" {
		return "", fmt.Errorf("locked external plugin package root is unavailable")
	}
	layout, ok := targetmeta.LookupPackageLayout(plugin.Format)
	if !ok {
		return "", fmt.Errorf("plugin package manifest root is unavailable")
	}
	if artifact.Plugin != nil {
		source := artifact.Plugin.Source
		if source.Kind == "path" && !artifact.IsLocal() {
			base := cache.RegistryCachePath(artifact.RegistryURL, artifact.Ref)
			if artifact.RegistryPath != "" && artifact.RegistryPath != "." {
				base = filepath.Join(base, filepath.FromSlash(artifact.RegistryPath))
			}
			root := filepath.Join(base, filepath.FromSlash(source.Path))
			if packageRootMatches(root, plugin.Files) {
				return filepath.Clean(root), nil
			}
		}
	}
	if manifestPath := artifact.PrimarySourcePath; manifestPath != "" {
		if !filepath.IsAbs(manifestPath) {
			manifestPath = filepath.Join(artifact.RegistryURL, filepath.FromSlash(manifestPath))
		}
		root := catalog.PackageRootFromManifest(manifestPath, layout.ManifestPath)
		if packageRootMatches(root, plugin.Files) {
			return root, nil
		}
	}
	if manifestPath := artifact.Path; manifestPath != "" {
		if !filepath.IsAbs(manifestPath) && artifact.IsLocal() {
			manifestPath = filepath.Join(artifact.RegistryURL, filepath.FromSlash(manifestPath))
		}
		if !filepath.IsAbs(manifestPath) {
			manifestPath = filepath.Join(cache.RegistryCachePath(artifact.RegistryURL, artifact.Ref), filepath.FromSlash(manifestPath))
		}
		root := catalog.PackageRootFromManifest(manifestPath, layout.ManifestPath)
		if packageRootMatches(root, plugin.Files) {
			return root, nil
		}
	}
	for _, snapshot := range exactGitSnapshotRoots() {
		base := snapshot
		if artifact.Plugin != nil && artifact.Plugin.Source.Kind == "git" {
			if artifact.Plugin.Source.Subdirectory != "" && artifact.Plugin.Source.Subdirectory != "." {
				base = filepath.Join(base, filepath.FromSlash(artifact.Plugin.Source.Subdirectory))
			}
		} else {
			if artifact.RegistryPath != "" && artifact.RegistryPath != "." {
				base = filepath.Join(base, filepath.FromSlash(artifact.RegistryPath))
			}
			if artifact.Plugin != nil && artifact.Plugin.Source.Kind == "path" && artifact.Plugin.Source.Path != "" && artifact.Plugin.Source.Path != "." {
				base = filepath.Join(base, filepath.FromSlash(artifact.Plugin.Source.Path))
			}
		}
		if packageRootMatches(base, plugin.Files) {
			return filepath.Clean(base), nil
		}
	}
	return "", fmt.Errorf("plugin package source root is unavailable")
}

func pluginMemberSourcePath(root, source string, inventory []ir.PluginFile) string {
	if source == "" {
		return ""
	}
	if filepath.IsAbs(source) {
		cleanSource := filepath.Clean(source)
		rel, err := filepath.Rel(root, cleanSource)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return cleanSource
		}
		slashSource := filepath.ToSlash(cleanSource)
		var match string
		for _, file := range inventory {
			if strings.HasSuffix(slashSource, "/"+file.Path) {
				if match != "" {
					return ""
				}
				match = file.Path
			}
		}
		if match != "" {
			return filepath.Join(root, filepath.FromSlash(match))
		}
		return ""
	}
	candidate := filepath.Clean(filepath.Join(root, filepath.FromSlash(source)))
	rel, err := filepath.Rel(root, candidate)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return ""
	}
	return candidate
}

func packageRootMatches(root string, files []ir.PluginFile) (matched bool) {
	if root == "" {
		return false
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	opened, err := os.OpenRoot(root)
	if err != nil {
		return false
	}
	defer func() {
		if err := opened.Close(); err != nil {
			matched = false
		}
	}()
	source := opened.FS()
	for _, file := range files {
		handle, err := source.Open(file.Path)
		if err != nil {
			return false
		}
		fileInfo, statErr := handle.Stat()
		if statErr == nil && (fileInfo.Size() < 0 || fileInfo.Size() > plugindecode.MaxPackageFileBytes) {
			_ = handle.Close()
			return false
		}
		data, readErr := io.ReadAll(io.LimitReader(handle, plugindecode.MaxPackageFileBytes+1))
		closeErr := handle.Close()
		if statErr != nil || readErr != nil || closeErr != nil || !fileInfo.Mode().IsRegular() || len(data) > plugindecode.MaxPackageFileBytes {
			return false
		}
		digest := sha256.Sum256(data)
		if hex.EncodeToString(digest[:]) != file.Digest || (fileInfo.Mode().Perm()&0o111 != 0) != file.Executable {
			return false
		}
	}
	return len(files) > 0
}

func exactGitSnapshotRoots() []string {
	root := filepath.Join(cache.CacheDir(), "exact-git", "snapshots")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var roots []string
	for _, entry := range entries {
		if entry.IsDir() {
			roots = append(roots, filepath.Join(root, entry.Name()))
		}
	}
	return roots
}

// CollectManagedPaths returns the managed paths (component subdirectories and
// root config files) for each machine-scope target that has resolved artifacts.
//
// The IsMachineScope filter below is a DECISION, not an oversight, and bead
// agent-marketplace-5exj.30 re-affirmed it after bead .27 made
// harness.TargetInfo.AggregateFiles.Project truthful and a repo-scope collector
// became a two-line edit. Repo-scope aggregates are recovered through
// internal/ownership's mandatory per-mutation raw-byte backups — root-keyed, so
// they can tell two repositories apart, which the archive layout in
// internal/backup structurally cannot — as each target migrates onto that store.
// The full argument, including why the three alternatives are worse, is in the
// internal/backup package doc; read it before widening this filter.
//
// TestCollectManagedPathsIsMachineScopeOnlyByDecision pins the filter so
// widening it is a deliberate act that fails a test naming the decision.
func CollectManagedPaths(resolved []resolver.ResolvedArtifact) map[hcc.Target]backup.ManagedPaths {
	seen := make(map[hcc.Target]bool)
	for _, r := range resolved {
		if !r.Source.IsMachineScope() {
			continue
		}
		for _, t := range r.Harnesses {
			seen[t] = true
		}
	}

	result := make(map[hcc.Target]backup.ManagedPaths, len(seen))
	for t := range seen {
		if t == hcc.Target(targetmeta.TargetCodex) {
			continue
		}
		root, ok := harness.MachineRoot(t)
		if !ok {
			continue
		}
		info, ok := harness.TargetInfoFor(t)
		if !ok {
			continue
		}
		// Machine-scope component directories can diverge from the repo-scope
		// component names (e.g. Windsurf writes machine-wide workflows to
		// global_workflows/). ComponentsForScope is the same source of truth
		// materialization uses, so backup coverage cannot drift from the
		// directories that are actually written.
		machineComponents := info.ComponentsForScope(true)
		// Shared aggregate configuration files used to live in a hand-maintained
		// rootConfigFiles map here, which had no Devin entry and therefore left
		// hooks.v1.json, config.json, and mcp_config.json outside backup coverage.
		// TargetInfo.AggregateFilesForScope is now the single declaration both
		// materialization and this collector read, populated from the target's
		// native-layout descriptor where one is registered, so a target cannot
		// declare an aggregate file that backups do not cover. Bead
		// agent-marketplace-5exj.27 made that declaration truthful — until then
		// Gemini's settings.json was merged into on every sync with no backup at
		// all, because it is not inside any Gemini component directory.
		machineAggregates := info.AggregateFilesForScope(true)
		mappedFiles, mappingErr := harness.NativeAggregateBackupFiles(t)
		if mappingErr != nil {
			slog.Error("resolve native aggregate backup files", "target", t, "error", mappingErr)
			continue
		}
		if len(harness.NativeAggregateInstalls(t)) > 0 || t == hcc.TargetOpenCode {
			destinations, err := harness.ResolveDestinations(t, true, ".")
			if err != nil {
				slog.Error("resolve native aggregate backup destinations", "target", t, "error", err)
				continue
			}
			machineAggregates = nil
			for _, destination := range destinations {
				if destination.Root == root {
					for _, rel := range destination.Info.AggregateFilesForScope(true) {
						path := filepath.Join(root, rel)
						mapped := false
						for _, file := range mappedFiles {
							mapped = mapped || file == path
						}
						if !mapped {
							machineAggregates = append(machineAggregates, rel)
						}
					}
				}
			}
		}
		relPaths := make([]string, 0, len(machineComponents)+len(machineAggregates))
		relPaths = append(relPaths, machineComponents...)
		for _, rel := range machineAggregates {
			// An aggregate can live inside a component directory that is already
			// archived whole (Claude's hooks/hooks.json inside hooks/). Adding it
			// again would write the same bytes into the archive twice; the
			// coverage is identical either way, so keep the archive minimal.
			if coveredByAncestor(rel, relPaths) {
				continue
			}
			relPaths = append(relPaths, rel)
		}
		result[t] = backup.ManagedPaths{Root: root, RelPaths: relPaths, MappedFiles: mappedFiles}
	}
	return result
}

// CollectCodexBackupPartitions resolves the two native machine roots as one
// logical backup set. An empty partition is retained so publication and restore
// can prove that both roots participated in the same operation.
func CollectCodexBackupPartitions(resolved []resolver.ResolvedArtifact) ([]backup.CodexPartition, error) {
	codex := hcc.Target(targetmeta.TargetCodex)
	selected := false
	for _, resource := range resolved {
		if !resource.Source.IsMachineScope() {
			continue
		}
		for _, target := range resource.Harnesses {
			selected = selected || target == codex
		}
	}
	partitions, err := CodexBackupPartitions()
	if err != nil {
		if !selected && errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if selected {
		return partitions, nil
	}
	for _, partition := range partitions {
		if len(partition.RelPaths) > 0 {
			return partitions, nil
		}
	}
	return nil, nil
}

// CodexBackupPartitions resolves the current native machine destinations.
func CodexBackupPartitions() ([]backup.CodexPartition, error) {
	codex := hcc.Target(targetmeta.TargetCodex)
	destinations, err := harness.ResolveDestinations(codex, true, ".")
	if err != nil {
		return nil, err
	}
	managed, err := materialize.CodexMachineManagedPaths(".")
	if err != nil {
		return nil, err
	}
	partitions := make([]backup.CodexPartition, 0, len(destinations))
	for _, destination := range destinations {
		partitions = append(partitions, backup.CodexPartition{ID: destination.ID, Root: destination.Root, RelPaths: managed[destination.ID]})
	}
	return partitions, nil
}

// coveredByAncestor reports whether rel is the same path as, or lives beneath,
// one of the already-collected managed paths. backup.Create archives a
// directory recursively, so a path covered this way is already recoverable.
//
// It is the predicate behind the backup-coverage contract asserted by
// TestCollectManagedPathsCoversEveryDeclaredAggregate: every declared
// machine-scope aggregate is recoverable, whether it is collected in its own
// right (Gemini's settings.json) or as part of a component directory (Claude's
// hooks/hooks.json).
func coveredByAncestor(rel string, collected []string) bool {
	rel = path.Clean(filepath.ToSlash(rel))
	for _, candidate := range collected {
		candidate = path.Clean(filepath.ToSlash(candidate))
		if rel == candidate || strings.HasPrefix(rel, candidate+"/") {
			return true
		}
	}
	return false
}

var errUnsafeGitignore = errors.New("gitignore is not a regular singly linked file")

func EnsureLocalConfigGitignored(repoRoot string) {
	localConfigPath := filepath.Join(repoRoot, ".agents", "config.local.yaml")
	if _, err := os.Stat(localConfigPath); err != nil {
		return
	}
	root, err := os.OpenRoot(repoRoot)
	if err != nil {
		slog.Warn("failed to open gitignore root", "path", repoRoot, "code", "pipeline.gitignore.write-refused", "error", err)
		return
	}
	defer func() { _ = root.Close() }()
	flags := os.O_RDWR | os.O_APPEND | os.O_CREATE | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	f, err := root.OpenFile(".gitignore", flags, 0o644)
	if err != nil {
		slog.Warn("refused gitignore update", "path", filepath.Join(repoRoot, ".gitignore"), "code", "pipeline.gitignore.write-refused", "error", err)
		return
	}
	defer func() { _ = f.Close() }()
	if err := appendLocalConfigIgnoreEntries(f); err != nil {
		slog.Warn("refused gitignore update", "code", "pipeline.gitignore.write-refused", "error", err)
	}
}

func appendLocalConfigIgnoreEntries(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat gitignore: %w", err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !ok || stat.Nlink != 1 {
		return errUnsafeGitignore
	}
	if err := syscall.SetNonblock(int(f.Fd()), false); err != nil {
		return fmt.Errorf("restore blocking gitignore I/O: %w", err)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return fmt.Errorf("read gitignore: %w", err)
	}
	entries := []string{".agents/config.local.yaml", ".agents/lock.local.yaml"}
	present := make(map[string]bool, len(entries))
	for _, line := range strings.Split(string(data), "\n") {
		present[strings.TrimSpace(line)] = true
	}
	var missing []string
	for _, entry := range entries {
		if !present[entry] {
			missing = append(missing, entry)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	addition := strings.Join(missing, "\n") + "\n"
	if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
		addition = "\n" + addition
	}
	if _, err := f.WriteString(addition); err != nil {
		return fmt.Errorf("append gitignore: %w", err)
	}
	return nil
}

// marketplaceSelectedCollections returns the direct, non-excluded Marketplace
// collection pins as display-only roots. Their members come from the resolver
// through the Marketplace resolver, so these never reach materialization.
func marketplaceSelectedCollections(cfg *config.Config) []resolver.ResolvedArtifact {
	if cfg == nil {
		return nil
	}
	var roots []resolver.ResolvedArtifact
	for _, entry := range cfg.Marketplaces {
		for _, pin := range entry.Resources {
			if pin.Kind != mpapi.KindCollection || !pin.Direct || cfg.MarketplacePinExcluded(entry, pin) {
				continue
			}
			if artifact, ok := marketplace.PinArtifact(entry, pin); ok {
				roots = append(roots, artifact)
			}
		}
	}
	return roots
}
