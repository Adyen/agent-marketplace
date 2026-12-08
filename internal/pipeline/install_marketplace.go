package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/marketplacelock"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

// MarketplaceConsentError carries the verified preview even when consent
// prevents mutation, so automation can log the exact artifact it declined.
type MarketplaceConsentError struct {
	Preview    string
	Prepared   *PreparedMarketplaceInstall
	Summary    MarketplaceInstallSummary
	Acceptable bool
	Err        error
}

type MarketplaceInstallResource struct {
	Name string
	Kind string
}

type MarketplaceInstallFinding struct {
	Resource string
	Severity string
	Message  string
}

type MarketplaceInstallSummary struct {
	Name         string
	Kind         string
	Sources      []string
	Resources    []MarketplaceInstallResource
	Findings     []MarketplaceInstallFinding
	Capabilities []string
}

var ErrMarketplaceInstallCollision error = consumerDiagnosticError("marketplace.install-collision")

type PreparedMarketplaceInstall struct {
	options             InstallOptions
	configPath          string
	plan                *marketplace.PreparedInstall
	preview             string
	targetHarnesses     []string
	allowedMarketplaces *[]string
	allowedRegistries   *[]string
	endpointConfigured  bool
}

func (e *MarketplaceConsentError) Error() string { return e.Err.Error() }
func (e *MarketplaceConsentError) Unwrap() error { return e.Err }

func isMarketplaceInstall(opts InstallOptions) bool {
	if opts.ExactMarketplaceLocator != nil {
		return true
	}
	if strings.TrimSpace(opts.Marketplace) != "" {
		return true
	}
	if len(opts.Args) != 1 {
		return false
	}
	raw := strings.TrimSpace(opts.Args[0])
	if strings.Contains(raw, ":") || strings.HasPrefix(strings.ToLower(raw), "http://") || strings.HasPrefix(strings.ToLower(raw), "https://") {
		return true
	}
	_, err := marketplace.ParseMarketplaceLocator(raw)
	return err == nil
}

func isMarketplaceEndpointRegistration(opts InstallOptions) bool {
	if opts.ExactMarketplaceLocator != nil || len(opts.Args) != 1 || strings.TrimSpace(opts.Marketplace) != "" || strings.TrimSpace(opts.FromURL) != "" {
		return false
	}
	raw := strings.TrimSpace(opts.Args[0])
	if !strings.HasPrefix(strings.ToLower(raw), "http://") && !strings.HasPrefix(strings.ToLower(raw), "https://") {
		return false
	}
	if _, err := marketplace.ParseMarketplaceLocator(raw); err == nil {
		return false
	}
	_, err := marketplace.NormalizeMarketplaceURL(raw)
	return err == nil
}

func registerMarketplaceEndpoint(ctx context.Context, opts InstallOptions, configPath string, ec *config.EffectiveConfig) (*InstallResult, error) {
	if opts.HasKind {
		return nil, fmt.Errorf("--kind is only supported when installing a resource")
	}
	endpoint, err := marketplace.NormalizeMarketplaceURL(opts.Args[0])
	if err != nil {
		return nil, err
	}
	allowed := []string(nil)
	if ec != nil && ec.Merged != nil && ec.Merged.AllowedMarketplaces != nil {
		allowed = *ec.Merged.AllowedMarketplaces
	}
	if err := config.ValidateMarketplaceURLs([]config.MarketplaceEntry{{URL: endpoint}}, allowed); err != nil {
		return nil, fmt.Errorf("marketplace endpoint rejected before network access: %w", err)
	}

	slog.Info("registering Marketplace endpoint", "url", endpoint, "config_path", configPath, "scope", opts.Scope)
	client, err := marketplace.NewClient(endpoint)
	if err != nil {
		return nil, err
	}
	wellKnown, err := client.WellKnown(ctx)
	if err != nil {
		if parsed := ParseGitWebURL(endpoint); parsed.Ok {
			return nil, fmt.Errorf("marketplace %s well-known document: %w; if this is a Git registry, use --from %q instead", endpoint, err, endpoint)
		}
		return nil, fmt.Errorf("marketplace %s well-known document: %w", endpoint, err)
	}
	canonical, err := marketplace.NormalizeMarketplaceURL(wellKnown.CanonicalURL)
	if err != nil {
		return nil, fmt.Errorf("marketplace %s reported an invalid canonical URL: %w", endpoint, err)
	}
	if canonical != endpoint {
		return nil, fmt.Errorf("marketplace endpoint %q reports canonical URL %q; install the canonical URL explicitly", endpoint, canonical)
	}
	entry := config.MarketplaceEntry{URL: canonical, InstanceID: wellKnown.InstanceID}
	if errs := config.ValidateMarketplaceEntries([]config.MarketplaceEntry{entry}); len(errs) > 0 {
		return nil, fmt.Errorf("invalid Marketplace identity: %w", errors.Join(errs...))
	}

	targetSource := installScopeSource(opts.Scope)
	var existingPath string
	if ec != nil && ec.Merged != nil {
		for _, configured := range ec.Merged.Marketplaces {
			configuredURL, normalizeErr := marketplace.NormalizeMarketplaceURL(configured.URL)
			if normalizeErr != nil {
				continue
			}
			sameURL := configuredURL == canonical
			sameInstance := configured.InstanceID == entry.InstanceID
			switch {
			case sameURL && !sameInstance:
				return nil, fmt.Errorf("marketplace endpoint %s is configured with instance ID %q but now reports %q", canonical, configured.InstanceID, entry.InstanceID)
			case sameInstance && !sameURL:
				return nil, fmt.Errorf("marketplace instance %q is already configured at %s; endpoint migration must be explicit", entry.InstanceID, configuredURL)
			case sameURL && sameInstance && configured.Source.Precedence() <= targetSource.Precedence() && existingPath == "":
				existingPath = marketplaceRegistrationConfigPath(ec, configured.Source, configPath)
			}
		}
	}
	if existingPath != "" {
		slog.Info("Marketplace endpoint already configured", "url", canonical, "instance_id", entry.InstanceID, "config_path", existingPath)
		return &InstallResult{MarketplaceEndpoint: canonical, MarketplaceConfigPath: existingPath, MarketplaceAlreadyConfigured: true}, nil
	}
	if _, err := MutateMarketplaceLayer(ctx, opts.RepoRoot, opts.LocalConfigDir, configPath, installScopeSource(opts.Scope), func(m *MarketplaceLayerMutation) error {
		return m.EnsureEndpoint(entry)
	}, nil); err != nil {
		return nil, fmt.Errorf("write Marketplace endpoint: %w", err)
	}
	slog.Info("Marketplace endpoint registered", "url", canonical, "instance_id", entry.InstanceID, "config_path", configPath)
	return &InstallResult{MarketplaceEndpoint: canonical, MarketplaceConfigPath: configPath}, nil
}

func installScopeSource(scope Scope) config.Source {
	switch scope {
	case ScopeUser:
		return config.UserPersonal
	case ScopeLocal:
		return config.RepoPersonal
	default:
		return config.RepoCommitted
	}
}

func marketplaceRegistrationConfigPath(ec *config.EffectiveConfig, source config.Source, targetPath string) string {
	switch source {
	case config.Organization:
		return ec.Organization.Path
	case config.UserPersonal:
		return ec.User.Path
	case config.RepoCommitted:
		return ec.Repo.Path
	case config.RepoPersonal:
		return targetPath
	default:
		return targetPath
	}
}

// Preview returns the verified human-readable install plan.
func (p *PreparedMarketplaceInstall) Preview() string {
	if p == nil {
		return ""
	}
	return p.preview
}

func (p *PreparedMarketplaceInstall) RequiresRiskAcceptance() bool {
	return p.RiskFindingCount() > 0
}

// RiskFindingCount returns the number of findings that require acceptance.
func (p *PreparedMarketplaceInstall) RiskFindingCount() int {
	if p == nil || p.plan == nil {
		return 0
	}
	return len(marketplaceInstallSummary(p.plan).Findings)
}

// PrepareMarketplaceInstall resolves and verifies an exact Marketplace install
// without mutating configuration. The returned plan is the only value accepted
// by CommitPreparedMarketplaceInstall.
func PrepareMarketplaceInstall(ctx context.Context, opts InstallOptions) (*PreparedMarketplaceInstall, error) {
	ObservePhase(ctx, PhasePrepare)
	if !isMarketplaceInstall(opts) || isMarketplaceEndpointRegistration(opts) {
		return nil, errors.New("marketplace resource install is required")
	}
	if err := RecoverDependencyTransactions(ctx); err != nil {
		return nil, err
	}
	if err := ValidateConsumerIntent(ctx, opts.RepoRoot, opts.LocalConfigDir); err != nil {
		return nil, err
	}
	configPath, err := ScopedConfigPath(opts.RepoRoot, opts.Scope)
	if err != nil {
		return nil, fmt.Errorf("resolve config path: %w", err)
	}
	if opts.Scope == ScopeRepo && config.IsHomeDir(opts.RepoRoot) {
		return nil, fmt.Errorf("cannot install to repo config from home directory: the project config path would overwrite %s; use --scope user to write to the global config instead", configPath)
	}
	if opts.Scope == ScopeRepo || opts.Scope == ScopeLocal {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("get current working directory for Marketplace install: %w", err)
		}
		if filepath.Clean(cwd) != filepath.Clean(opts.RepoRoot) {
			switch opts.Scope {
			case ScopeRepo:
				cwdConfig := config.ProjectConfigPath(cwd)
				if _, statErr := os.Stat(cwdConfig); errors.Is(statErr, os.ErrNotExist) {
					opts.RepoRoot = filepath.Clean(cwd)
					configPath = config.ProjectConfigPath(opts.RepoRoot)
				} else if statErr != nil {
					return nil, fmt.Errorf("stat cwd project config %s: %w", cwdConfig, statErr)
				}
			case ScopeLocal:
				opts.LocalConfigDir = filepath.Clean(cwd)
				configPath = config.LocalConfigPath(opts.LocalConfigDir)
			}
		}
	}
	ws, err := workspaceForRoots(opts.RepoRoot, opts.LocalConfigDir)
	if err != nil {
		return nil, err
	}
	locator, err := marketplaceInstallLocator(opts)
	if err != nil {
		return nil, err
	}
	if targetID, _, scoped := nameutil.SplitPlaceKind(locator.Kind); scoped {
		return nil, refuseDirectPlaceInstall(ctx, ws, opts, locator, targetID)
	}
	opts.ExactMarketplaceLocator = &locator
	ec := LoadEffective(ctx, ConfigLoadOnline, config.LoadEffectiveOptions{RepoRoot: ws.RepoRoot(), LocalConfigDir: ws.LocalConfigDir()}, nil)
	if len(ec.Errors) > 0 {
		return nil, errors.Join(ec.Errors...)
	}
	return prepareMarketplaceInstall(ctx, opts, configPath, &ec)
}

func prepareMarketplaceInstall(ctx context.Context, opts InstallOptions, configPath string, ec *config.EffectiveConfig) (*PreparedMarketplaceInstall, error) {
	if ec == nil || len(ec.TargetHarnesses) == 0 {
		return nil, &TargetHarnessSetMissingError{}
	}
	locator, err := marketplaceInstallLocator(opts)
	if err != nil {
		return nil, err
	}
	if opts.HasKind && !marketplaceKindMatches(opts.Kind, locator.Kind) {
		return nil, fmt.Errorf("--kind %s does not match Marketplace locator kind %s", opts.Kind, locator.Kind)
	}
	if opts.InstalledName != "" {
		if err := marketplace.ValidateInstalledName(opts.InstalledName); err != nil {
			return nil, err
		}
	}
	entry, err := resolveMarketplaceEntry(locator, opts.Marketplace, ec.Merged)
	if err != nil {
		return nil, err
	}
	allowed := []string(nil)
	if ec.Merged != nil && ec.Merged.AllowedMarketplaces != nil {
		allowed = *ec.Merged.AllowedMarketplaces
	}
	if err := config.ValidateMarketplaceURLs([]config.MarketplaceEntry{entry}, allowed); err != nil {
		return nil, fmt.Errorf("marketplace endpoint rejected before network access: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	allowedRegistries := []string(nil)
	if ec.Merged != nil && ec.Merged.AllowedRegistries != nil {
		allowedRegistries = *ec.Merged.AllowedRegistries
	}
	resolverMP := marketplace.NewResolver()
	resolverMP.AllowedRegistries = allowedRegistries
	plan, err := resolverMP.PrepareLocator(ctx, entry, locator, hccTargetsFromStrings(ec.TargetHarnesses))
	if err != nil {
		return nil, err
	}
	if opts.InstalledName != "" {
		plan.Pin.InstalledName = opts.InstalledName
	}
	if err := checkMarketplaceInstallCollision(ctx, opts, ec, plan); err != nil {
		return nil, err
	}
	preview, err := marketplaceInstallPreview(plan)
	if err != nil {
		return nil, err
	}
	var preparedAllowedMarketplaces, preparedAllowedRegistries *[]string
	if ec.Merged != nil {
		preparedAllowedMarketplaces = cloneStringPolicy(ec.Merged.AllowedMarketplaces)
		preparedAllowedRegistries = cloneStringPolicy(ec.Merged.AllowedRegistries)
	}
	return &PreparedMarketplaceInstall{
		options:             opts,
		configPath:          configPath,
		plan:                plan,
		preview:             preview,
		targetHarnesses:     slices.Clone(ec.TargetHarnesses),
		allowedMarketplaces: preparedAllowedMarketplaces,
		allowedRegistries:   preparedAllowedRegistries,
		endpointConfigured:  hasMarketplaceIdentity(ec.Merged, plan.Entry),
	}, nil
}

func marketplaceInstallLocator(opts InstallOptions) (marketplace.MarketplaceLocator, error) {
	if opts.ExactMarketplaceLocator != nil {
		return *opts.ExactMarketplaceLocator, nil
	}
	if len(opts.Args) != 1 {
		return marketplace.MarketplaceLocator{}, fmt.Errorf("marketplace install requires exactly one resource locator")
	}
	return marketplaceLocator(opts.Args[0], opts.Marketplace)
}

func refuseDirectPlaceInstall(
	ctx context.Context,
	ws Workspace,
	opts InstallOptions,
	locator marketplace.MarketplaceLocator,
	targetID string,
) error {
	if opts.Scope != ScopeUser {
		return fmt.Errorf("marketplace.profile.invalid-scope: place target %s requires user scope", targetID)
	}
	ec := LoadEffective(ctx, ConfigLoadStrict, config.LoadEffectiveOptions{
		RepoRoot: ws.RepoRoot(), LocalConfigDir: ws.LocalConfigDir(),
	}, nil)
	if err := errors.Join(ec.Errors...); err != nil {
		return err
	}
	entry, err := resolveMarketplaceEntry(locator, opts.Marketplace, ec.Merged)
	if err != nil {
		return err
	}
	if err := config.ValidateMarketplaceURLs([]config.MarketplaceEntry{entry}, ec.AllowedMarketplaces); err != nil {
		return fmt.Errorf("marketplace endpoint rejected before network access: %w", err)
	}
	if !slices.Contains(ec.PlaceTargets, targetID) {
		return fmt.Errorf("target.place.disabled: target %s is not enabled", targetID)
	}
	binding, err := PrepareDeployedPlaceApproval(ctx, ws, targetID)
	if err != nil {
		return fmt.Errorf("target.place.unavailable: target %s: %w", targetID, err)
	}
	if err := targetprofile.RequireApproval(binding); err != nil {
		return fmt.Errorf("target %s approval: %w", targetID, err)
	}
	return fmt.Errorf(
		"target.place.direct-install-unsupported: select the scoped package in user configuration and run sync for target %s",
		targetID,
	)
}

func CommitPreparedMarketplaceInstall(ctx context.Context, prepared *PreparedMarketplaceInstall) (*InstallResult, error) {
	if prepared == nil || prepared.plan == nil {
		return nil, errors.New("marketplace install was not prepared")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := evaluateMarketplaceConsent(prepared.plan, true); err != nil {
		return nil, err
	}
	ws, err := workspaceForRoots(prepared.options.RepoRoot, prepared.options.LocalConfigDir)
	if err != nil {
		return nil, err
	}
	if err := RecoverDependencyTransactions(ctx); err != nil {
		return nil, err
	}
	if err := ValidateConsumerIntent(ctx, ws.RepoRoot(), ws.LocalConfigDir()); err != nil {
		return nil, err
	}
	pins := marketplaceInstallPins(prepared.plan)
	lockOverlay, err := preparedMarketplaceLockOverlay(prepared.configPath, installScopeSource(prepared.options.Scope), prepared.plan.Entry, pins)
	if err != nil {
		return nil, err
	}
	ec := LoadEffective(ctx, ConfigLoadOnline, config.LoadEffectiveOptions{RepoRoot: ws.RepoRoot(), LocalConfigDir: ws.LocalConfigDir(), FileOverlays: lockOverlay}, nil)
	var allowedMarketplaces, allowedRegistries *[]string
	if ec.Merged != nil {
		allowedMarketplaces = ec.Merged.AllowedMarketplaces
		allowedRegistries = ec.Merged.AllowedRegistries
	}
	if !equalStringPolicy(prepared.allowedMarketplaces, allowedMarketplaces) {
		return nil, errors.New("allowed_marketplaces changed after Marketplace install preview; preview again")
	}
	if !equalStringPolicy(prepared.allowedRegistries, allowedRegistries) {
		return nil, errors.New("allowed_registries changed after Marketplace install preview; preview again")
	}
	if len(ec.Errors) > 0 {
		return nil, errors.Join(ec.Errors...)
	}
	if !slices.Equal(ec.TargetHarnesses, prepared.targetHarnesses) {
		return nil, errors.New("target harnesses changed after Marketplace install preview; preview again")
	}
	commitEntry := prepared.plan.Entry
	if current, ok := marketplaceIdentity(ec.Merged, prepared.plan.Entry); ok {
		commitEntry.Alias = current.Alias
	} else if prepared.endpointConfigured {
		return nil, errors.New("marketplace endpoint changed after install preview; preview again")
	}
	if err := checkMarketplaceInstallCollision(ctx, prepared.options, &ec, prepared.plan, lockOverlay); err != nil {
		return nil, err
	}
	identities := marketplaceInstallIdentities(prepared.plan)
	var syncRes ResolveResult
	var synced SyncResult
	_, err = MutateMarketplaceLayer(ctx, prepared.options.RepoRoot, prepared.options.LocalConfigDir, prepared.configPath, installScopeSource(prepared.options.Scope), func(m *MarketplaceLayerMutation) error {
		return m.IncludePins(commitEntry, pins)
	}, func() ([]error, error) {
		syncOpts := append(silentSyncOptsForInstall(prepared.options), withMarketplaceInstall(prepared.plan, installScopeSource(prepared.options.Scope)), withMarketplaceMode(marketplaceInstallResolveMode(prepared.plan, ec.Merged)))
		syncOpts = append(syncOpts, withSyncResultCapture(&syncRes))
		var syncErr error
		synced, syncErr = syncAfterInstall(ctx, prepared.options, identities, syncOpts...)
		return synced.Warnings, syncErr
	})
	if err != nil && synced.Report == nil {
		return nil, err
	}
	installed := make([]string, 0, len(identities))
	for _, identity := range identities {
		installed = append(installed, identity.name)
	}
	alsoSelected, preview := relatedRequirementArtifacts(syncRes, identities)
	return &InstallResult{
		Report:    synced.Report,
		Installed: installed, IsCollection: len(prepared.plan.CollectionMembers) > 0,
		CollectionLabel: prepared.plan.Pin.Name, MarketplacePreview: prepared.preview,
		MarketplaceSummary: marketplaceInstallSummary(prepared.plan), RequirementWarnings: synced.Warnings,
		AlsoSelected: alsoSelected, ImpliedPreview: preview,
	}, err
}

func marketplaceInstallResolveMode(plan *marketplace.PreparedInstall, cfg *config.Config) resolver.MarketplaceResolveMode {
	if marketplacePlanNeedsRevalidation(plan) {
		return resolver.MarketplaceResolveModeCached
	}
	if cfg != nil {
		cache := marketplace.DefaultCache()
		for _, entry := range cfg.Marketplaces {
			for _, pin := range entry.Resources {
				if cfg.MarketplacePinExcluded(entry, pin) {
					continue
				}
				if marketplacePinCachedRejected(cache, entry, pin) {
					return resolver.MarketplaceResolveModeCached
				}
			}
		}
	}
	return resolver.MarketplaceResolveModeCachedNoFetch
}

func marketplacePinCachedRejected(cache *marketplace.Cache, entry config.MarketplaceEntry, pin config.MarketplaceResourcePin) bool {
	entry.URL = canonicalMarketplaceURL(entry.URL)
	var rev store.AssessedResourceRevision
	var ok bool
	var err error
	if pin.Acquisition == config.MarketplaceAcquisitionIndexOnly {
		identity := marketplace.IndexOnlyIdentity{Marketplace: entry.InstanceID, RegistryID: pin.RegistryID, Commit: pin.RegistryCommit, ManifestDigest: pin.RegistryManifestDigest}
		rev, ok, err = cache.ReadIndexOnlyResourceRevision(identity, pin.RegistryID, pin.Kind, pin.Name, pin.Digest)
	} else {
		rev, ok, err = cache.ReadResourceRevision(entry.URL, pin.RegistryID, pin.Kind, pin.Name, pin.Digest)
	}
	return err == nil && ok && rev.Assessment.Decision == store.AssessmentDecisionReject
}

func marketplacePlanNeedsRevalidation(plan *marketplace.PreparedInstall) bool {
	if plan.Revision.Assessment.Decision == store.AssessmentDecisionReject {
		return true
	}
	for _, member := range plan.CollectionMembers {
		if marketplacePlanNeedsRevalidation(member) {
			return true
		}
	}
	return false
}

func marketplaceInstallSummary(plan *marketplace.PreparedInstall) MarketplaceInstallSummary {
	summary := MarketplaceInstallSummary{Name: plan.Pin.Name, Kind: plan.Pin.Kind}
	sources, capabilities := map[string]struct{}{}, map[string]struct{}{}
	findings := map[MarketplaceInstallFinding]struct{}{}
	var add func(*marketplace.PreparedInstall, bool)
	add = func(current *marketplace.PreparedInstall, leaf bool) {
		source := nonEmpty(current.Pin.RegistrySlug, current.Pin.RegistryID)
		if source != "" {
			sources[source] = struct{}{}
		}
		for _, capability := range current.Artifact.Manifest.Capabilities {
			capabilities[capability] = struct{}{}
		}
		for _, finding := range current.Revision.Assessment.Findings {
			if current.Revision.EffectiveAvailability == string(mpapi.AvailabilityOperatorExposed) && finding.Policy == "reject" {
				continue
			}
			message := nonEmpty(finding.Message, finding.Code)
			findings[MarketplaceInstallFinding{Resource: current.Pin.Name, Severity: finding.Severity, Message: message}] = struct{}{}
		}
		if leaf {
			summary.Resources = append(summary.Resources, MarketplaceInstallResource{Name: current.Pin.Name, Kind: current.Pin.Kind})
		}
		for _, member := range current.CollectionMembers {
			add(member, len(member.CollectionMembers) == 0)
		}
	}
	add(plan, len(plan.CollectionMembers) == 0)
	for source := range sources {
		summary.Sources = append(summary.Sources, source)
	}
	for capability := range capabilities {
		summary.Capabilities = append(summary.Capabilities, capability)
	}
	for finding := range findings {
		summary.Findings = append(summary.Findings, finding)
	}
	sort.Strings(summary.Sources)
	sort.Strings(summary.Capabilities)
	slices.SortFunc(summary.Resources, func(a, b MarketplaceInstallResource) int {
		if byKind := strings.Compare(a.Kind, b.Kind); byKind != 0 {
			return byKind
		}
		return strings.Compare(a.Name, b.Name)
	})
	slices.SortFunc(summary.Findings, func(a, b MarketplaceInstallFinding) int {
		if byResource := strings.Compare(a.Resource, b.Resource); byResource != 0 {
			return byResource
		}
		if bySeverity := strings.Compare(a.Severity, b.Severity); bySeverity != 0 {
			return bySeverity
		}
		return strings.Compare(a.Message, b.Message)
	})
	return summary
}

func cloneStringPolicy(policy *[]string) *[]string {
	if policy == nil {
		return nil
	}
	cloned := slices.Clone(*policy)
	return &cloned
}

func equalStringPolicy(a, b *[]string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return slices.Equal(*a, *b)
}

func hasMarketplaceIdentity(cfg *config.Config, want config.MarketplaceEntry) bool {
	_, ok := marketplaceIdentity(cfg, want)
	return ok
}

func marketplaceIdentity(cfg *config.Config, want config.MarketplaceEntry) (config.MarketplaceEntry, bool) {
	if cfg != nil {
		for _, entry := range cfg.Marketplaces {
			if canonicalMarketplaceURL(entry.URL) == canonicalMarketplaceURL(want.URL) && entry.InstanceID == want.InstanceID {
				return entry, true
			}
		}
	}
	return config.MarketplaceEntry{}, false
}

func marketplaceInstallPins(plan *marketplace.PreparedInstall) []config.MarketplaceResourcePin {
	if len(plan.CollectionMembers) == 0 {
		return []config.MarketplaceResourcePin{config.EnsureMarketplaceDirectPin(plan.Pin)}
	}
	pins := make([]config.MarketplaceResourcePin, 1, int64(len(plan.CollectionMembers))+1)
	pins[0] = plan.Pin
	for _, member := range plan.CollectionMembers {
		pins = append(pins, member.Pin)
	}
	return pins
}

func marketplaceInstallIdentities(plan *marketplace.PreparedInstall) []resourceIdentity {
	if len(plan.CollectionMembers) == 0 {
		var placeKind string
		if _, _, scoped := nameutil.SplitPlaceKind(plan.Pin.Kind); scoped {
			placeKind = plan.Pin.Kind
		}
		return []resourceIdentity{{kind: plan.Resolved.Kind, placeKind: placeKind, name: plan.Pin.Name}}
	}
	identities := make([]resourceIdentity, 0, len(plan.CollectionMembers))
	for _, member := range plan.CollectionMembers {
		var placeKind string
		if _, _, scoped := nameutil.SplitPlaceKind(member.Pin.Kind); scoped {
			placeKind = member.Pin.Kind
		}
		identities = append(identities, resourceIdentity{
			kind: member.Resolved.Kind, placeKind: placeKind, name: member.Pin.Name,
		})
	}
	return identities
}

func marketplaceProtocolKind(kind ir.ResourceKind) string {
	if kind == ir.KindMcpServer {
		return "mcpserver"
	}
	return kind.String()
}

func marketplaceKindMatches(kind ir.ResourceKind, locatorKind string) bool {
	return marketplaceProtocolKind(kind) == locatorKind
}

func marketplaceLocator(raw, selector string) (marketplace.MarketplaceLocator, error) {
	if strings.TrimSpace(selector) != "" && !strings.Contains(raw, ":") && !strings.HasPrefix(strings.ToLower(raw), "http://") && !strings.HasPrefix(strings.ToLower(raw), "https://") {
		if strings.HasPrefix(strings.ToLower(selector), "http://") || strings.HasPrefix(strings.ToLower(selector), "https://") {
			endpoint, err := marketplace.NormalizeMarketplaceURL(selector)
			if err != nil {
				return marketplace.MarketplaceLocator{}, err
			}
			raw = endpoint + "/s/" + raw
		} else {
			raw = selector + ":" + raw
		}
	}
	loc, err := marketplace.ParseMarketplaceLocator(raw)
	if err != nil {
		return loc, fmt.Errorf("invalid Marketplace locator: %w", err)
	}
	if selector != "" && loc.Alias != "" && !strings.Contains(selector, "://") {
		loc.Alias, loc.Marketplace = selector, selector
	}
	return loc, nil
}

func resolveMarketplaceEntry(locator marketplace.MarketplaceLocator, selector string, cfg *config.Config) (config.MarketplaceEntry, error) {
	if cfg == nil {
		cfg = &config.Config{}
	}
	want := locator.URL
	alias := locator.Alias
	if selector != "" {
		if strings.Contains(selector, "://") {
			var err error
			want, err = marketplace.NormalizeMarketplaceURL(selector)
			if err != nil {
				return config.MarketplaceEntry{}, err
			}
			alias = ""
		} else {
			alias = selector
		}
	}
	for _, entry := range cfg.Marketplaces {
		canonical, err := marketplace.NormalizeMarketplaceURL(entry.URL)
		if err != nil {
			continue
		}
		if (alias != "" && entry.Alias == alias) || (want != "" && canonical == want) {
			entry.URL = canonical
			return entry, nil
		}
	}
	if alias != "" {
		return config.MarketplaceEntry{}, fmt.Errorf("marketplace alias %q is not configured; configure it or use a browser URL locator", alias)
	}
	if want == "" {
		return config.MarketplaceEntry{}, fmt.Errorf("marketplace endpoint is required")
	}
	return config.MarketplaceEntry{URL: want}, nil
}

func preparedMarketplaceLockOverlay(configPath string, source config.Source, entry config.MarketplaceEntry, pins []config.MarketplaceResourcePin) (_ map[string][]byte, retErr error) {
	v4Cfg, err := config.LoadV4ConfigIfPresent(configPath, source)
	if err != nil {
		return nil, err
	}
	if v4Cfg == nil {
		return nil, nil
	}
	hasMarketplace := false
	for name := range v4Cfg.Sources {
		if v4Cfg.AcquiresMarketplace(name) {
			hasMarketplace = true
			break
		}
	}
	if !hasMarketplace {
		return nil, nil
	}
	lockPath, err := marketplaceLayerLockPath(configPath)
	if err != nil {
		return nil, err
	}
	_, lockErr := os.Lstat(lockPath)
	if lockErr != nil && !errors.Is(lockErr, os.ErrNotExist) {
		return nil, lockErr
	}
	// The prepared evidence belongs to the future selection, not the authored
	// root. Stage that same selection through the layer editor before binding
	// either overlay; exact lock validation must never see half of the pair.
	staging, err := newConfigStagingManager()
	if err != nil {
		return nil, err
	}
	defer closeConfigStaging(staging, "Marketplace install preflight", &retErr)
	staged, err := staging.Path(configPath)
	if err != nil {
		return nil, err
	}
	editor, err := config.OpenLayerEditor(config.LayerTarget{Source: source, StagedPath: staged, DeclaringPath: configPath})
	if err != nil {
		return nil, err
	}
	// This overlay repairs evidence for an existing source only. Do not let a
	// future edit recreate an endpoint removed since the consent preview.
	binding, found, err := editor.LookupMarketplaceSource(entry.URL)
	if err != nil {
		return nil, err
	}
	if !found {
		if lockErr != nil {
			return nil, &config.V4ValidationError{Code: "v4.marketplace-lock-mismatch", Path: configPath, Msg: "prepared Marketplace endpoint has no authored source"}
		}
		binding, err = editor.EnsureMarketplaceSource(entry.URL)
		if err != nil {
			return nil, err
		}
	}
	if err := editor.IncludeMarketplacePins(binding, pins); err != nil {
		return nil, err
	}
	candidate, err := editor.Render()
	if err != nil {
		return nil, err
	}
	// A present lock remains the exact pre-existing collision view. Still
	// validate the future edit before that view can trigger any acquisition.
	if lockErr == nil {
		return nil, nil
	}
	mergeEntry := entry
	mergeEntry.Source = source
	repaired, err := marketplacelock.MergePinsToV4(editor.RenderedV4(), lockfile.Document{Scope: lockfile.Scope(source.LockScope())}, mergeEntry, pins, marketplace.DefaultCache())
	if err != nil {
		return nil, err
	}
	data, err := lockfile.Encode(repaired)
	if err != nil {
		return nil, err
	}
	overlays := map[string][]byte{lockPath: data}
	for _, staged := range staging.files {
		overlays[staged.requested] = candidate.Bytes
		overlays[staged.destination] = candidate.Bytes
	}
	return overlays, nil
}

func checkMarketplaceInstallCollision(ctx context.Context, opts InstallOptions, ec *config.EffectiveConfig, plan *marketplace.PreparedInstall, lockOverlays ...map[string][]byte) error {
	var overlays map[string][]byte
	if len(lockOverlays) > 0 {
		overlays = lockOverlays[0]
	}
	if len(plan.CollectionMembers) > 0 {
		seen := make(map[string]*marketplace.PreparedInstall, len(plan.CollectionMembers))
		for _, member := range plan.CollectionMembers {
			kind := marketplaceProtocolKind(member.Resolved.Kind)
			key := kind + "\x00" + marketplaceInstalledName(member.Pin)
			if previous, ok := seen[key]; ok {
				if !sameMarketplacePlanIdentity(previous, member) {
					return fmt.Errorf("%w: collection leaves collide on %s installed name %q", ErrMarketplaceInstallCollision, kind, marketplaceInstalledName(member.Pin))
				}
				continue
			}
			seen[key] = member
			if err := checkMarketplaceInstallCollision(ctx, opts, ec, member, overlays); err != nil {
				return err
			}
		}
		return nil
	}
	installed := marketplaceInstalledName(plan.Pin)
	installSource := installScopeSource(opts.Scope)
	if ec.Merged != nil {
		for _, entry := range ec.Merged.Marketplaces {
			for _, pin := range entry.Resources {
				if pin.Kind != plan.Pin.Kind || marketplaceInstalledName(pin) != installed || ec.Merged.MarketplacePinExcluded(entry, pin) {
					continue
				}
				if sameMarketplacePinIdentity(entry.URL, entry.InstanceID, pin, plan) {
					continue
				}
				if !marketplaceInstallScopesCollide(entry.Source, entry.Required, installSource) {
					continue
				}
				return marketplaceInstallCollisionError("marketplace "+pin.Kind, pin.Name, installed)
			}
		}
	}
	// Resolve the pre-existing selection without mutating or materializing it.
	// This includes registry and local resources, and remains valid when there
	// are no Git registries at all.
	if ctx.Err() != nil {
		return ctx.Err()
	}
	marketplaceMode := resolver.MarketplaceResolveModeRefresh
	if overlays != nil {
		marketplaceMode = marketplaceInstallResolveMode(plan, ec.Merged)
	}
	ws, err := workspaceForRoots(opts.RepoRoot, opts.LocalConfigDir)
	if err != nil {
		return err
	}
	resolved := Resolve(ctx, ResolveOptions{Workspace: ws, CatalogMode: catalog.LoadModeCached, CatalogOption: opts.CatalogOption, MarketplaceMode: &marketplaceMode, ReadOnlyExactLocks: true, AllowMissingReadOnlyLocks: true, EffectiveOpts: config.LoadEffectiveOptions{FileOverlays: overlays}})
	if len(resolved.Errors) > 0 {
		return errors.Join(resolved.Errors...)
	}
	return checkResolvedMarketplaceInstallCollision(resolved.Resolved, plan, installSource)
}

// A required machine selection also controls the repository harness: a
// non-required repository installation cannot shadow it.
func marketplaceInstallScopesCollide(existing config.Source, required bool, installing config.Source) bool {
	return existing.IsMachineScope() == installing.IsMachineScope() ||
		(existing.IsMachineScope() && required && !installing.IsMachineScope())
}

func checkResolvedMarketplaceInstallCollision(resolved []resolver.ResolvedArtifact, plan *marketplace.PreparedInstall, installSource config.Source) error {
	if len(plan.CollectionMembers) > 0 {
		for _, member := range plan.CollectionMembers {
			if err := checkResolvedMarketplaceInstallCollision(resolved, member, installSource); err != nil {
				return err
			}
		}
		return nil
	}
	installed := marketplaceInstalledName(plan.Pin)
	for _, existing := range resolved {
		if existing.Kind != plan.Resolved.Kind || marketplaceResolvedInstalledName(existing) != installed {
			continue
		}
		if sameResolvedMarketplaceIdentity(existing, plan) {
			continue
		}
		if !marketplaceInstallScopesCollide(existing.Source, existing.Required, installSource) {
			continue
		}
		return marketplaceInstallCollisionError(existing.Kind.String(), existing.Name, installed)
	}
	return nil
}

func marketplaceInstallCollisionError(kind, name, installed string) error {
	return fmt.Errorf("%w: %s %q collides with installed name %q; use --as <name> to install the resource individually under a different local name", ErrMarketplaceInstallCollision, kind, name, installed)
}

func sameMarketplacePinIdentity(url, instanceID string, pin config.MarketplaceResourcePin, plan *marketplace.PreparedInstall) bool {
	existingURL := canonicalMarketplaceURL(url)
	planURL := canonicalMarketplaceURL(plan.Entry.URL)
	return existingURL != "" && existingURL == planURL && instanceID == plan.Entry.InstanceID &&
		pin.RegistryID == plan.Pin.RegistryID && pin.Kind == plan.Pin.Kind && pin.Name == plan.Pin.Name
}

func sameMarketplacePlanIdentity(a, b *marketplace.PreparedInstall) bool {
	return canonicalMarketplaceURL(a.Entry.URL) != "" &&
		canonicalMarketplaceURL(a.Entry.URL) == canonicalMarketplaceURL(b.Entry.URL) &&
		a.Entry.InstanceID == b.Entry.InstanceID && a.Pin.RegistryID == b.Pin.RegistryID &&
		a.Pin.Kind == b.Pin.Kind && a.Pin.Name == b.Pin.Name
}

func sameResolvedMarketplaceIdentity(existing resolver.ResolvedArtifact, plan *marketplace.PreparedInstall) bool {
	existingURL := canonicalMarketplaceURL(existing.MarketplaceURL)
	planURL := canonicalMarketplaceURL(plan.Entry.URL)
	canonicalName := existing.MarketplaceResourceName
	if canonicalName == "" {
		canonicalName = existing.Name
	}
	return existing.IsMarketplace && existingURL != "" && existingURL == planURL &&
		existing.MarketplaceInstanceID == plan.Entry.InstanceID && existing.MarketplaceRegistryID == plan.Pin.RegistryID &&
		existing.Kind == plan.Resolved.Kind && canonicalName == plan.Pin.Name
}

func marketplaceResolvedInstalledName(existing resolver.ResolvedArtifact) string {
	if existing.InstalledName != "" {
		return existing.InstalledName
	}
	return existing.Name
}

func canonicalMarketplaceURL(raw string) string {
	canonical, err := marketplace.NormalizeMarketplaceURL(raw)
	if err != nil {
		return ""
	}
	return canonical
}

func marketplaceInstalledName(pin config.MarketplaceResourcePin) string {
	if pin.InstalledName != "" {
		return pin.InstalledName
	}
	return pin.Name
}

func evaluateMarketplaceConsent(plan *marketplace.PreparedInstall, accept bool) error {
	// Evaluate the virtual collection revision before descending into leaves. A
	// collection finding is part of the trust decision even though the root has
	// no materialized artifact.
	preview := plan.Preview()
	if err := validateMarketplacePreviewConsentRecursive(preview); err != nil {
		return err
	}
	summary := marketplaceInstallSummary(plan)
	if len(summary.Findings) > 0 && !accept {
		return fmt.Errorf("marketplace install requires risk acceptance: %d security finding(s); re-run with --accept-risk (or --yes)", len(summary.Findings))
	}
	return nil
}

func validateMarketplacePreviewConsentRecursive(preview marketplace.InstallPreview) error {
	for _, finding := range preview.Findings {
		outcome := strings.ToLower(strings.TrimSpace(finding.PolicyOutcome))
		switch outcome {
		case "allow", "warn":
			continue
		case "reject":
			if preview.OperatorExposed {
				continue
			}
			return fmt.Errorf("marketplace revision is rejected by policy (%s: %s); --accept-risk cannot bypass policy rejection", marketplace.QuoteTerminal(finding.Code), marketplace.QuoteTerminal(finding.Message))
		default:
			return fmt.Errorf("marketplace finding %s has unknown policy outcome %q; refusing to continue", marketplace.QuoteTerminal(finding.Code), marketplace.QuoteTerminal(finding.PolicyOutcome))
		}
	}
	for _, member := range preview.CollectionMembers {
		if err := validateMarketplacePreviewConsentRecursive(member); err != nil {
			return err
		}
	}
	return nil
}

type marketplacePreviewFinding struct {
	Code          marketplace.TerminalString `json:"code"`
	Severity      marketplace.TerminalString `json:"severity"`
	Message       marketplace.TerminalString `json:"message"`
	File          marketplace.TerminalString `json:"file"`
	Line          int                        `json:"line"`
	Analyzer      marketplace.TerminalString `json:"analyzer"`
	PolicyOutcome marketplace.TerminalString `json:"policy_outcome"`
}

type marketplacePreviewLeaf struct {
	RegistryID             marketplace.TerminalString   `json:"registry_id"`
	RegistrySlug           marketplace.TerminalString   `json:"registry_slug"`
	Kind                   marketplace.TerminalString   `json:"kind"`
	Name                   marketplace.TerminalString   `json:"name"`
	InstalledName          marketplace.TerminalString   `json:"installed_name"`
	Revision               marketplace.TerminalString   `json:"revision"`
	ContentDigest          marketplace.TerminalString   `json:"content_digest"`
	ArchiveDigest          marketplace.TerminalString   `json:"archive_digest"`
	Acquisition            marketplace.TerminalString   `json:"acquisition"`
	RegistryCommit         marketplace.TerminalString   `json:"registry_commit,omitempty"`
	RegistryManifestDigest marketplace.TerminalString   `json:"registry_manifest_digest,omitempty"`
	License                marketplace.TerminalString   `json:"license,omitempty"`
	Findings               []marketplacePreviewFinding  `json:"findings"`
	Capabilities           []marketplace.TerminalString `json:"capabilities"`
}

func marketplacePreviewFindings(values []hccartifact.CanonicalFinding) []marketplacePreviewFinding {
	findings := make([]marketplacePreviewFinding, 0, len(values))
	for _, finding := range values {
		analyzer := finding.Analyzer
		if analyzer == "" {
			analyzer = finding.AnalyzerVersion
		}
		findings = append(findings, marketplacePreviewFinding{
			Code: marketplace.TerminalString(finding.Code), Severity: marketplace.TerminalString(finding.Severity), Message: marketplace.TerminalString(finding.Message),
			File: marketplace.TerminalString(finding.File), Line: finding.Line, Analyzer: marketplace.TerminalString(analyzer),
			PolicyOutcome: marketplace.TerminalString(finding.PolicyOutcome),
		})
	}
	slices.SortFunc(findings, func(a, b marketplacePreviewFinding) int {
		left, _ := json.Marshal(a)
		right, _ := json.Marshal(b)
		return strings.Compare(string(left), string(right))
	})
	return findings
}

func marketplacePreviewLeafFromPreview(preview marketplace.InstallPreview) marketplacePreviewLeaf {
	caps := slices.Clone(preview.Capabilities)
	sort.Strings(caps)
	return marketplacePreviewLeaf{
		RegistryID: marketplace.TerminalString(preview.RegistryID), RegistrySlug: marketplace.TerminalString(preview.RegistrySlug),
		Kind: marketplace.TerminalString(preview.Kind), Name: marketplace.TerminalString(preview.Name),
		InstalledName: marketplace.TerminalString(preview.InstalledName), Revision: marketplace.TerminalString(preview.Revision),
		ContentDigest: marketplace.TerminalString(preview.ContentDigest), ArchiveDigest: marketplace.TerminalString(preview.ArchiveDigest),
		Acquisition:    marketplace.TerminalString(nonEmpty(preview.Acquisition, config.MarketplaceAcquisitionMirror)),
		RegistryCommit: marketplace.TerminalString(preview.RegistryCommit), RegistryManifestDigest: marketplace.TerminalString(preview.RegistryManifestDigest),
		License: marketplace.TerminalString(preview.License), Findings: marketplacePreviewFindings(preview.Findings),
		Capabilities: marketplace.TerminalStrings(caps),
	}
}

func marketplacePreviewLeaves(members []marketplace.InstallPreview) []marketplacePreviewLeaf {
	leaves := make([]marketplacePreviewLeaf, 0, len(members))
	var appendLeaves func([]marketplace.InstallPreview)
	appendLeaves = func(values []marketplace.InstallPreview) {
		for _, member := range values {
			if len(member.CollectionMembers) > 0 {
				appendLeaves(member.CollectionMembers)
				continue
			}
			leaves = append(leaves, marketplacePreviewLeafFromPreview(member))
		}
	}
	appendLeaves(members)
	slices.SortFunc(leaves, func(a, b marketplacePreviewLeaf) int {
		left, _ := json.Marshal(a)
		right, _ := json.Marshal(b)
		return strings.Compare(string(left), string(right))
	})
	return leaves
}

func marketplacePreviewFindingsText(findings []marketplacePreviewFinding) string {
	if len(findings) == 0 {
		return "findings: none"
	}
	var result strings.Builder
	fmt.Fprintf(&result, "findings (%d):", len(findings))
	for i, finding := range findings {
		fmt.Fprintf(&result, "\n  %d. severity: %s", i+1, marketplace.QuoteTerminal(string(finding.Severity)))
		if finding.Message != "" {
			fmt.Fprintf(&result, "\n     message: %s", marketplace.QuoteTerminal(string(finding.Message)))
		}
		if finding.File != "" {
			fmt.Fprintf(&result, "\n     location: %s", marketplace.QuoteTerminal(string(finding.File)))
			if finding.Line > 0 {
				fmt.Fprintf(&result, ":%d", finding.Line)
			}
		}
		fmt.Fprintf(&result, "\n     code: %s", marketplace.QuoteTerminal(string(finding.Code)))
		if finding.PolicyOutcome != "" {
			fmt.Fprintf(&result, "\n     policy: %s", marketplace.QuoteTerminal(string(finding.PolicyOutcome)))
		}
		if finding.Analyzer != "" {
			fmt.Fprintf(&result, "\n     analyzer: %s", marketplace.QuoteTerminal(string(finding.Analyzer)))
		}
	}
	return result.String()
}

func marketplaceInstallPreview(plan *marketplace.PreparedInstall) (string, error) {
	preview := plan.Preview()
	findings := marketplacePreviewFindingsText(marketplacePreviewFindings(preview.Findings))
	caps := slices.Clone(preview.Capabilities)
	sort.Strings(caps)
	capabilitiesJSON, err := json.Marshal(marketplace.TerminalStrings(caps))
	if err != nil {
		return "", fmt.Errorf("encode Marketplace capability preview: %w", err)
	}
	capabilities := string(capabilitiesJSON)
	if len(caps) == 0 {
		capabilities = marketplace.QuoteTerminal("none")
	}
	provenance := fmt.Sprintf("registry_url=%s ref=%s path=%s generator=%s", marketplace.QuoteTerminal(preview.Provenance.RegistryURL), marketplace.QuoteTerminal(preview.Provenance.Ref), marketplace.QuoteTerminal(preview.Provenance.Path), marketplace.QuoteTerminal(preview.Provenance.Generator))
	result := fmt.Sprintf("Marketplace install preview:\nmarketplace: %s (%s)\ninstance_id: %s\nregistry: %s (%s)\nkind: %s\nname: %s\ninstalled_name: %s\nrevision: %s\ncontent_digest: %s\narchive_digest: %s\nacquisition: %s\nregistry_commit: %s\nregistry_manifest_digest: %s\nlicense: %s\n%s\ncapabilities: %s\nprovenance: %s", marketplace.QuoteTerminal(displayMarketplace(plan)), marketplace.QuoteTerminal(preview.MarketplaceURL), marketplace.QuoteTerminal(preview.InstanceID), marketplace.QuoteTerminal(preview.RegistrySlug), marketplace.QuoteTerminal(preview.RegistryID), marketplace.QuoteTerminal(preview.Kind), marketplace.QuoteTerminal(preview.Name), marketplace.QuoteTerminal(preview.InstalledName), marketplace.QuoteTerminal(preview.Revision), marketplace.QuoteTerminal(preview.ContentDigest), marketplace.QuoteTerminal(preview.ArchiveDigest), marketplace.QuoteTerminal(nonEmpty(preview.Acquisition, config.MarketplaceAcquisitionMirror)), marketplace.QuoteTerminal(nonEmpty(preview.RegistryCommit, "none")), marketplace.QuoteTerminal(nonEmpty(preview.RegistryManifestDigest, "none")), marketplace.QuoteTerminal(nonEmpty(preview.License, "none")), findings, capabilities, provenance)
	if len(preview.CollectionMembers) == 0 {
		return result, nil
	}
	leaves := marketplacePreviewLeaves(preview.CollectionMembers)
	for i := range leaves {
		leaves[i].Kind = marketplace.TerminalString(nameutil.FormatPlaceKindDisplay(string(leaves[i].Kind)))
	}
	encodedLeaves, err := json.Marshal(leaves)
	if err != nil {
		return "", fmt.Errorf("encode Marketplace collection leaf preview: %w", err)
	}
	return result + "\ncollection_leaves: " + string(encodedLeaves), nil
}

func displayMarketplace(plan *marketplace.PreparedInstall) string {
	if plan.Entry.Alias != "" {
		return plan.Entry.Alias
	}
	return plan.Entry.URL
}

func nonEmpty(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
