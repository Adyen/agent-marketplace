package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/marketplacelock"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/skill"
	"github.com/Adyen/agent-marketplace/internal/telemetry"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

// Scope is the destination layer for an install/remove operation.
type Scope string

const (
	ScopeRepo  Scope = "repo"  // <repo>/.agents/config.yaml (default)
	ScopeUser  Scope = "user"  // ~/.agents/config.yaml
	ScopeLocal Scope = "local" // <repo>/.agents/config.local.yaml
)

// ParseScope parses a scope string, returning an error for unknown values.
func ParseScope(s string) (Scope, error) {
	switch Scope(strings.ToLower(strings.TrimSpace(s))) {
	case ScopeRepo, Scope(""):
		return ScopeRepo, nil
	case ScopeUser:
		return ScopeUser, nil
	case ScopeLocal:
		return ScopeLocal, nil
	default:
		return "", fmt.Errorf("unknown scope %q: must be one of repo, user, local", s)
	}
}

type CleanupDependencyCommitter func(context.Context, string, []StagedConfigEdit, []dependencytxn.ReadAssertion, dependencytxn.CommitScope) error

// RemoveOptions holds the arguments for a remove operation.
type RemoveOptions struct {
	RepoRoot            string
	ResourceName        string
	Kind                ir.ResourceKind
	HasKind             bool
	Scope               Scope
	ScopeSpecified      bool
	FromURL             string // --from flag: ad-hoc registry URL
	FromRef             string // --ref flag: git ref for --from
	FromPath            string // --path flag: subdirectory for --from
	DependencyReconcile DependencyReconciler
	CleanupDependencies CleanupDependencyCommitter
	configStaging       *configStagingManager
	workspace           *Workspace
	warningSink         *[]error
	reportSink          **materialize.Report
}

// RemoveResult holds the outcome of a remove operation.
type RemoveResult struct {
	Report            *materialize.Report
	RemovedName       string
	IsCollection      bool
	CollectionVia     string // non-empty when a collection member was excluded
	RemovedRegistry   bool   // true when --from was used without a name (entire entry removed)
	ExcludedRegistry  bool   // true when an entire registry from a lower layer was suppressed via exclude_all
	ExcludedURL       string // the registry URL suppressed when ExcludedRegistry is true
	ExcludedScope     Scope  // the scope at which the registry was suppressed
	InferredUserScope bool   // true when scope was not specified and inferred to user scope
	Warnings          []error
}

// Remove removes a resource from the appropriate config layer and re-syncs.
// It handles collection detection, scope inference, scope boundary validation,
// per-scope config editing, and --from ad-hoc registry removal.
func removeWorkspace(opts RemoveOptions) (Workspace, error) {
	if opts.workspace != nil {
		return *opts.workspace, nil
	}
	return workspaceForRoots(opts.RepoRoot, "")
}

func syncAfterRemove(ctx context.Context, opts RemoveOptions, extra ...silentSyncOpt) error {
	ws, err := removeWorkspace(opts)
	if err != nil {
		return err
	}
	if opts.configStaging != nil {
		edits, err := opts.configStaging.Edits()
		if err != nil {
			return err
		}
		if err := preflightHookRemoval(ctx, ws, edits, nil); err != nil {
			return err
		}
		extra = append(extra, withConfigStaging(opts.configStaging))
	}
	if opts.DependencyReconcile != nil {
		extra = append(extra, withDependencyReconciler(opts.DependencyReconcile))
	}
	synced, err := silentSyncCollect(ctx, ws, extra...)
	if opts.reportSink != nil {
		*opts.reportSink = synced.Report
	}
	if opts.warningSink != nil {
		*opts.warningSink = append(*opts.warningSink, synced.Warnings...)
	}
	return err
}

func Remove(ctx context.Context, opts RemoveOptions) (result *RemoveResult, retErr error) {
	var warnings []error
	var report *materialize.Report
	opts.warningSink = &warnings
	opts.reportSink = &report
	ws, err := workspaceForRoots(opts.RepoRoot, "")
	if err != nil {
		return nil, err
	}
	if err := RecoverDependencyTransactions(ctx); err != nil {
		return nil, err
	}
	if validationErr := ValidateConsumerIntent(ctx, ws.RepoRoot(), ws.LocalConfigDir()); validationErr != nil {
		return nil, validationErr
	}
	opts.workspace = &ws
	defer func() {
		if result == nil && report != nil {
			result = &RemoveResult{}
		}
		if result != nil {
			result.Warnings = warnings
			result.Report = report
		}
	}()
	if opts.DependencyReconcile == nil && materialize.HasActiveNativeHooks(ws.MaterializeRoot()) {
		opts.DependencyReconcile = commitRemovalConfig
	}
	if opts.DependencyReconcile != nil {
		opts.configStaging, err = newConfigStagingManager()
		if err != nil {
			return nil, err
		}
		defer closeConfigStaging(opts.configStaging, "remove", &retErr)
	}

	tel := telemetry.TelemetryFromContext(ctx)
	var removeSpan telemetry.Span
	if tel != nil {
		ctx, removeSpan = tel.StartSpan(ctx, "agent_marketplace.pipeline.remove", removeOptionAttrs(opts))
	}
	defer func() {
		if removeSpan != (telemetry.Span{}) {
			removeSpan.SetAttributes(removeResultAttrs(result, retErr))
			removeSpan.End()
		}
	}()

	// --from ad-hoc registry path.
	if fromURL := strings.TrimSpace(opts.FromURL); fromURL != "" {
		return removeFromAdHoc(ctx, opts, fromURL)
	}

	name := strings.TrimSpace(opts.ResourceName)
	if name == "" {
		return nil, fmt.Errorf("resource name is required")
	}

	mergedCfg, repoCfg, orgCfg, err := loadRemoveConfig(ctx, ws)
	if err != nil {
		if result, handled, removeErr := removeMissingMarketplaceSelection(ctx, opts, ws, name, err); handled {
			return result, removeErr
		}
		return nil, err
	}

	earlyTarget, err := resolvedResourceByNameInScope(earlyRemovalCandidates(mergedCfg, name), name, opts.Kind, opts.HasKind, mergedCfg, opts.Scope, opts.ScopeSpecified)
	if err != nil {
		return nil, err
	}
	marketplaceCfg := mergedCfg
	if earlyTarget != nil {
		scoped := *mergedCfg
		scoped.Marketplaces = nil
		if earlyTarget.IsMarketplace {
			for _, entry := range mergedCfg.Marketplaces {
				if entry.Source == earlyTarget.Source && entry.URL == earlyTarget.RegistryURL {
					scoped.Marketplaces = append(scoped.Marketplaces, entry)
				}
			}
		}
		marketplaceCfg = &scoped
	}
	// Organization resources must also be disambiguated against catalog-selected
	// resources, which are absent from the early authored-selection candidates.
	organizationResource := earlyTarget != nil && earlyTarget.IsMarketplace && earlyTarget.Source == config.Organization && earlyTarget.Kind != ir.KindCollection
	if !organizationResource {
		if result, handled, err := removeMarketplaceSelection(ctx, opts, marketplaceCfg, name); handled {
			return result, err
		}
	}

	// Collections disappear during expansion, so locate their owning selection
	// before resolving ordinary resources.
	if (!opts.HasKind || opts.Kind == ir.KindCollection) && (earlyTarget == nil || !earlyTarget.IsMarketplace && earlyTarget.Kind == ir.KindCollection) {
		selection, effective, err := findCollectionRemovalSelection(opts.RepoRoot, mergedCfg, orgCfg, name, opts.Scope, opts.ScopeSpecified)

		if err != nil {
			return nil, err
		}
		if selection != nil {
			if selection.Required {
				return nil, fmt.Errorf("collection %q is required and cannot be removed", name)
			}
			if err := config.ValidateScopeBoundary(selection.Source, scopeToConfigSource(effective)); err != nil {
				var boundaryErr *config.ScopeBoundaryError
				if errors.As(err, &boundaryErr) {
					return nil, fmt.Errorf("cannot exclude collection %q at %s scope: collection is managed at %s level. %s", name, effective, selection.Source, boundaryErr.Suggestion)
				}
				return nil, err
			}
			if selection.RegistryScoped {
				registryURL, registryPath := collectionRegistryLocation(selection)
				entry := config.RegistryEntry{
					URL:           registryURL,
					Path:          registryPath,
					Ref:           strings.TrimSpace(selection.Ref),
					V4Kind:        selection.V4Kind,
					SourceHarness: strings.TrimSpace(selection.SourceHarness),
				}
				// Removing an explicitly selected collection drops its include
				// and records a source-scoped exclusion, matching --from removal.
				if err := editRemovalSelection(opts.RepoRoot, effective, opts.configStaging, entry, ir.KindCollection, name, config.SelectionExclude); err != nil {
					return nil, err
				}
			} else {
				providers := collectionProviderEntries(mergedCfg, name)
				if err := editRemovalLayer(opts.RepoRoot, effective, opts.configStaging, func(m *LayerMutation) error {
					return m.SetLayerExclude(config.ResourceLocator{Kind: ir.KindCollection, Name: name}, providers)
				}); err != nil {
					return nil, err
				}
			}
			if err := syncAfterRemove(ctx, opts); err != nil {
				return nil, err
			}
			return &RemoveResult{RemovedName: name, IsCollection: true, InferredUserScope: !opts.ScopeSpecified && effective == ScopeUser}, nil
		}
	}

	ws, err = removeWorkspace(opts)
	if err != nil {
		return nil, err
	}
	resolvedResult := Resolve(ctx, ResolveOptions{Workspace: ws, SkipInventory: true, ReadOnlyExactLocks: true})
	if len(resolvedResult.Errors) > 0 {
		return nil, errors.Join(resolvedResult.Errors...)
	}
	resolved := removalResourceCandidates(resolvedResult, name)

	target, err := resolvedResourceByNameInScope(resolved, name, opts.Kind, opts.HasKind, mergedCfg, opts.Scope, opts.ScopeSpecified)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, fmt.Errorf("resource %q is not currently enabled", name)
	}

	// required:true skills are immune to remove from any scope.
	if target.Required {
		return nil, fmt.Errorf("%s %q is required and cannot be removed", skill.KindLabel(target.Kind), name)
	}

	if target.IsMarketplace && target.Source == config.Organization {
		for _, entry := range resolvedResult.MergedCfg.Marketplaces {
			if entry.Source != target.Source {
				continue
			}
			for _, pin := range entry.Resources {
				if config.MarketplaceCatalogKey(entry, pin) == target.CatalogKey {
					return excludeOrganizationMarketplacePin(ctx, opts, entry, pin, name)
				}
			}
		}
		return nil, fmt.Errorf("%w: organization Marketplace resource %q no longer matches its resolved pin", ErrMarketplaceRemoveNotSelected, name)
	}

	// Determine the effective scope: caller-specified takes precedence;
	// otherwise infer from the skill's source layer.
	effective := opts.Scope
	inferredUserScope := false
	if !opts.ScopeSpecified {
		effective = inferRemoveScope(*target)
		inferredUserScope = effective == ScopeUser
	}
	if err := config.ValidateScopeBoundary(target.Source, scopeToConfigSource(effective)); err != nil {
		var boundaryErr *config.ScopeBoundaryError
		if errors.As(err, &boundaryErr) {
			return nil, fmt.Errorf("cannot exclude %s %q at %s scope: resource is managed at %s level. %s",
				skill.KindLabel(target.Kind), name, effective, target.Source, boundaryErr.Suggestion)
		}
		return nil, err
	}

	// Skill comes from a collection — write an exclude in the active scope so
	// the collection stays installed but this member is suppressed.
	if target.Via != "" {
		if err := excludeCollectionMember(opts.RepoRoot, effective, opts.configStaging, target, name); err != nil {
			return nil, err
		}
		if err := syncAfterRemove(ctx, opts); err != nil {
			return nil, err
		}
		return &RemoveResult{RemovedName: name, CollectionVia: target.Via, InferredUserScope: inferredUserScope}, nil
	}

	stillRequired := len(target.RequiredBy) > 0 && mergedCfg.RequiresExpansionEnabled()
	if err := removeResource(opts.RepoRoot, effective, opts.configStaging, repoCfg, target, name, opts.ScopeSpecified, stillRequired); err != nil {
		return nil, enrichRemoveError(err, name, target)
	}

	if err := syncAfterRemove(ctx, opts); err != nil {
		return nil, err
	}
	return &RemoveResult{RemovedName: name, InferredUserScope: inferredUserScope}, nil
}

func hasTopLevelCollectionSelection(cfg *config.Config, name string) bool {
	if cfg == nil {
		return false
	}
	name = strings.TrimSpace(name)
	for _, selected := range cfg.Collections.Include {
		if strings.TrimSpace(selected) == name {
			return true
		}
	}
	return false
}

type collectionRemovalSelection struct {
	Source         config.Source
	Required       bool
	RegistryScoped bool
	RegistryURL    string
	RegistryPath   string
	Ref            string
	V4Kind         config.V4SourceKind
	SourceHarness  string
}

// findCollectionRemovalSelection finds the collection occurrence owned by the
// requested scope. Merged config is used for policy, not file selection.
func findCollectionRemovalSelection(repoRoot string, mergedCfg, orgCfg *config.Config, name string, requested Scope, specified bool) (*collectionRemovalSelection, Scope, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, "", nil
	}

	scopes := []Scope{ScopeRepo, ScopeLocal, ScopeUser}
	if specified {
		scopes = []Scope{requested}
	}
	for _, scope := range scopes {
		selection, err := collectionSelectionAtScope(repoRoot, scope, name, mergedCfg)
		if err != nil {
			return nil, "", err
		}
		if selection != nil {
			return selection, scope, nil
		}
	}

	// Preserve machine ownership so an explicit repo/local attempt can return a
	// scope-boundary refusal. Never use another repo/local occurrence as a
	// fallback: that would edit an ineffective scope and report success.
	if specified {
		for _, scope := range []Scope{ScopeUser, ScopeRepo, ScopeLocal} {
			selection, err := collectionSelectionAtScope(repoRoot, scope, name, mergedCfg)
			if err != nil {
				return nil, "", err
			}
			if selection != nil && selection.Source.IsMachineScope() {
				return selection, requested, nil
			}
		}
	}

	// Preserve organization ownership so unscoped removal can infer user scope
	// and explicit repo/local removal can enforce the boundary.
	if selection := collectionSelectionInConfig(orgCfg, config.Organization, name, mergedCfg); selection != nil {
		if specified {
			return selection, requested, nil
		}
		return selection, inferCollectionRemoveScope(selection), nil
	}

	if specified {
		if mergedCfg != nil {
			for _, entry := range mergedCfg.Registries {
				if !entry.Source.IsMachineScope() || !collectionSelectedInEntry(entry, name) {
					continue
				}
				return &collectionRemovalSelection{
					Source:         entry.Source,
					Required:       entry.Required,
					RegistryScoped: true,
					RegistryURL:    entry.URL,
					RegistryPath:   entry.Path,
					Ref:            entry.Ref,
					V4Kind:         entry.V4Kind,
					SourceHarness:  entry.SourceHarness,
				}, requested, nil
			}
		}
	}
	return nil, "", nil
}

func collectionSelectionAtScope(repoRoot string, scope Scope, name string, mergedCfg *config.Config) (*collectionRemovalSelection, error) {
	configPath, err := scopedConfigPath(repoRoot, scope)
	if err != nil {
		return nil, fmt.Errorf("resolve config path: %w", err)
	}
	return collectionSelectionAtPath(configPath, scopeToConfigSource(scope), name, mergedCfg)
}

func collectionSelectionAtPath(configPath string, source config.Source, name string, mergedCfg *config.Config) (*collectionRemovalSelection, error) {
	cfg, err := config.LoadConfigFromPath(configPath)
	if err != nil {
		return nil, fmt.Errorf("load config %q: %w", configPath, err)
	}
	return collectionSelectionInConfig(cfg, source, name, mergedCfg), nil
}

func collectionSelectionInConfig(cfg *config.Config, source config.Source, name string, mergedCfg *config.Config) *collectionRemovalSelection {
	if cfg == nil {
		return nil
	}

	if hasTopLevelCollectionSelection(cfg, name) {
		return &collectionRemovalSelection{
			Source: source,
			// A top-level selection has no provider identity, so only explicit
			// required collection selections can be attributed safely.
			Required: collectionRequiredInConfig(mergedCfg, name),
		}
	}
	for _, entry := range cfg.Registries {
		if !collectionSelectedInEntry(entry, name) {
			continue
		}
		entrySource := entry.Source
		if entrySource == config.SourceUnset {
			entrySource = source
		}
		selectedEntry := entry
		selectedEntry.Source = entrySource
		return &collectionRemovalSelection{
			Source:         entrySource,
			Required:       collectionRequiredInRegistry(mergedCfg, name, selectedEntry),
			RegistryScoped: true,
			RegistryURL:    entry.URL,
			RegistryPath:   entry.Path,
			Ref:            entry.Ref,
			V4Kind:         entry.V4Kind,
			SourceHarness:  entry.SourceHarness,
		}
	}
	return nil
}

func inferCollectionRemoveScope(selection *collectionRemovalSelection) Scope {
	if selection == nil {
		return ScopeRepo
	}
	if selection.Source == config.RepoPersonal {
		return ScopeLocal
	}
	if selection.Source.IsMachineScope() {
		return ScopeUser
	}
	return ScopeRepo
}

func collectionRegistryLocation(selection *collectionRemovalSelection) (url, path string) {
	url = strings.TrimSpace(selection.RegistryURL)
	path = strings.TrimSpace(selection.RegistryPath)
	// A path-only registry is represented as Path in the in-memory entry.
	if url == "" && path != "" {
		return path, ""
	}
	return url, path
}

func collectionSelectedInEntry(entry config.RegistryEntry, name string) bool {
	for _, selected := range entry.Collections.Include {
		if strings.TrimSpace(selected) == name {
			return true
		}
	}
	return false
}

func collectionProviderEntries(cfg *config.Config, name string) []config.RegistryEntry {
	if cfg == nil {
		return nil
	}
	seen := map[string]bool{}
	var providers []config.RegistryEntry
	for _, entry := range cfg.Registries {
		if !collectionSelectedInEntry(entry, name) {
			continue
		}
		kind := entry.V4Kind
		if kind == "" {
			if entry.IsLocal() {
				kind = config.V4SourceDirectory
			} else {
				kind = config.V4SourceGit
			}
		}
		if kind != config.V4SourceGit && kind != config.V4SourceDirectory {
			continue
		}
		identity := string(kind) + "|" + config.NormalizeGitURL(entry.URL) + "|" + strings.TrimSpace(entry.Ref) + "|" + config.NormalizeRegistryPath(entry.Path) + "|" + strings.TrimSpace(entry.SourceHarness)
		if seen[identity] {
			continue
		}
		seen[identity] = true
		entry.V4Kind = kind
		providers = append(providers, entry)
	}
	return providers
}

// collectionRequiredInConfig checks only explicit required collection
// selections. Provider-wide policy needs the selected registry identity and is
// handled by collectionRequiredInRegistry.
func collectionRequiredInConfig(cfg *config.Config, name string) bool {
	if cfg == nil {
		return false
	}
	for _, entry := range cfg.Registries {
		if entry.Required && collectionSelectedInEntry(entry, name) {
			return true
		}
	}
	return false
}

// collectionRequiredInRegistry applies required policy only to the registry
// entry that actually provides the selected collection. A required provider at
// another physical URL/path/ref must not make an optional collection immutable;
// config-layer source is intentionally not part of physical identity.
// Tag policy uses actual collection tags when callers have catalog context.
// Without that context, a non-empty required tag policy remains protected
// conservatively so an unknown collection cannot bypass required immunity.
func collectionRequiredInRegistry(cfg *config.Config, name string, selected config.RegistryEntry, collectionTags ...[]string) bool {
	if selected.Required {
		return true
	}
	if cfg == nil {
		return false
	}
	tagsProvided := len(collectionTags) > 0
	var tags []string
	if tagsProvided {
		tags = collectionTags[0]
	}
	for _, entry := range cfg.Registries {
		if !entry.Required || !registryEntriesShareIdentity(entry, selected) {
			continue
		}
		if collectionSelectedInEntry(entry, name) || requiredCollectionAutoSelects(entry) {
			return true
		}
		if len(entry.Tags) > 0 && (!tagsProvided || config.HasMatchingTag(tags, entry.Tags)) {
			return true
		}
	}
	return false
}

func registryEntriesShareIdentity(a, b config.RegistryEntry) bool {
	return config.NormalizeGitURL(a.URL) == config.NormalizeGitURL(b.URL) &&
		config.NormalizeRegistryPath(a.Path) == config.NormalizeRegistryPath(b.Path) &&
		strings.TrimSpace(a.Ref) == strings.TrimSpace(b.Ref)
}

// requiredCollectionAutoSelects mirrors resolver selection policy for the
// collection kind. Required providers select every kind when no explicit
// include exists; tag providers are intentionally excluded because matching
// requires the collection's catalog metadata.
func requiredCollectionAutoSelects(entry config.RegistryEntry) bool {
	collectionSelector := entry.SelectorForKind(ir.KindCollection)
	if collectionSelector.ExcludeAll {
		return false
	}
	if entry.Tags != nil {
		return false
	}
	for _, kind := range config.AllKinds {
		if len(entry.SelectorForKind(kind).Include) > 0 {
			return false
		}
	}
	return true
}

func loadRemoveConfig(ctx context.Context, ws Workspace) (mergedCfg, repoCfg, orgCfg *config.Config, err error) {
	ec := LoadEffective(ctx, ConfigLoadOnline, config.LoadEffectiveOptions{RepoRoot: ws.RepoRoot(), LocalConfigDir: ws.LocalConfigDir()}, nil)
	if len(ec.Errors) > 0 && !config.OnlyRegistryURLBlockedErrors(ec.Errors) {
		return nil, nil, nil, errors.Join(ec.Errors...)
	}
	return ec.Merged, ec.Repo.Config, ec.Organization.Config, nil
}

func removeMissingMarketplaceSelection(ctx context.Context, opts RemoveOptions, ws Workspace, name string, loadErr error) (result *RemoveResult, handled bool, retErr error) {
	if !config.MissingMarketplaceEvidence(loadErr) {
		return nil, false, nil
	}
	intent := config.ReadIntent(ctx, config.LoadEffectiveOptions{RepoRoot: ws.RepoRoot(), LocalConfigDir: ws.LocalConfigDir()})
	if len(intent.Errors) != 0 {
		return nil, false, nil
	}
	if err := MarketplaceAllowlistError(intent); err != nil {
		return nil, false, nil
	}
	candidates, missing, skipped, err := missingMarketplaceRemovalCandidates(intent, name)
	if err != nil {
		return nil, true, err
	}
	if len(missing) == 0 {
		return nil, false, nil
	}
	from := ""
	if strings.TrimSpace(opts.FromURL) != "" {
		from, err = config.NormalizeMarketplaceURL(opts.FromURL)
		if err != nil {
			return nil, false, nil
		}
	}
	effective := LoadEffective(ctx, ConfigLoadOnline, config.LoadEffectiveOptions{
		RepoRoot: ws.RepoRoot(), LocalConfigDir: ws.LocalConfigDir(), SkipMarketplaceSelections: skipped,
	}, nil)
	for _, candidate := range marketplaceRemovalCandidates(effective.Merged, name) {
		if candidate.Source == config.Organization {
			candidates = append(candidates, candidate)
		}
	}
	if from != "" {
		candidates = slices.DeleteFunc(candidates, func(candidate resolver.ResolvedArtifact) bool {
			if !candidate.IsMarketplace {
				return true
			}
			endpoint, err := config.NormalizeMarketplaceURL(candidate.RegistryURL)
			return err != nil || endpoint != from
		})
	}
	if opts.FromURL != "" && !opts.ScopeSpecified {
		opts.Scope = ScopeRepo
		opts.ScopeSpecified = true
	}
	target, err := resolvedResourceByNameInScope(candidates, name, opts.Kind, opts.HasKind, nil, opts.Scope, opts.ScopeSpecified)
	if err != nil {
		return nil, true, err
	}
	match := missingMarketplaceSelectionForTarget(target, missing)
	if match == nil {
		return nil, false, nil
	}
	if match.request.Required {
		return nil, true, fmt.Errorf("marketplace %s %q is required and cannot be removed", match.request.MarketplaceKind(), name)
	}
	if strings.TrimSpace(opts.FromURL) != "" {
		_, isMarketplaceEndpoint, err := marketplaceRemovalSource(effective.Merged, opts)
		if err != nil {
			return nil, true, err
		}
		if !isMarketplaceEndpoint {
			return nil, false, nil
		}
	}
	for _, issue := range effective.Errors {
		if !removalCanBootstrapLockEvidence(issue) {
			return nil, true, errors.Join(effective.Errors...)
		}
	}
	scope := inferMarketplaceRemoveScope(match.source)
	if opts.ScopeSpecified {
		scope = opts.Scope
	}
	if err := config.ValidateScopeBoundary(match.source, scopeToConfigSource(scope)); err != nil {
		return nil, true, err
	}

	createdStaging := false
	if opts.configStaging == nil {
		opts.configStaging, err = newConfigStagingManager()
		if err != nil {
			return nil, true, err
		}
		createdStaging = true
	}
	if createdStaging {
		defer closeConfigStaging(opts.configStaging, "remove", &retErr)
	}
	entry := config.MarketplaceEntry{URL: match.url, Alias: match.sourceName, Source: match.source}
	if err := editRemovalLayer(opts.RepoRoot, scope, opts.configStaging, func(m *LayerMutation) error {
		binding, found, err := m.editor.LookupMarketplaceSource(entry.URL)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("marketplace endpoint %q has no v4 source in this layer", entry.URL)
		}
		return m.editor.RemoveMarketplaceRequest(binding, match.request)
	}); err != nil {
		return nil, true, err
	}
	edits, err := opts.configStaging.Edits()
	if err != nil {
		return nil, true, err
	}
	overlays := stagedConfigOverlays(edits, nil)
	stagedIntent := config.ReadIntent(ctx, config.LoadEffectiveOptions{
		RepoRoot: ws.RepoRoot(), LocalConfigDir: ws.LocalConfigDir(), FileOverlays: overlays,
	})
	if len(stagedIntent.Errors) > 0 {
		return nil, true, errors.Join(stagedIntent.Errors...)
	}
	if err := MarketplaceAllowlistError(stagedIntent); err != nil {
		return nil, true, err
	}
	if err := preflightHookRemoval(ctx, ws, edits, nil); err != nil {
		return nil, true, err
	}
	if _, err := commitRemovalConfig(ctx, ws.RepoRoot(), ws.LocalConfigDir(), false, edits); err != nil {
		return nil, true, err
	}
	opts.configStaging = nil
	if err := syncAfterRemove(ctx, opts); err != nil {
		return nil, true, err
	}
	return &RemoveResult{RemovedName: name, IsCollection: match.request.Kind == "collection", InferredUserScope: !opts.ScopeSpecified && scope == ScopeUser}, true, nil
}

type missingMarketplaceSelection struct {
	source     config.Source
	sourceName string
	url        string
	request    config.V4ResourceRequest
}

func missingMarketplaceRemovalCandidates(intent config.Intent, name string) ([]resolver.ResolvedArtifact, []missingMarketplaceSelection, []config.MarketplaceSelectionToSkip, error) {
	var candidates []resolver.ResolvedArtifact
	var missing []missingMarketplaceSelection
	var skipped []config.MarketplaceSelectionToSkip
	for _, source := range []config.Source{config.UserPersonal, config.RepoCommitted, config.RepoPersonal} {
		layer := intent.Layers[source]
		if !layer.Present() || layer.Err() != nil {
			continue
		}
		var current *lockfile.Document
		if len(layer.MarketplaceSources()) > 0 {
			paths, err := config.ResolveConfigLockPaths(layer.Path)
			if err != nil {
				return nil, nil, nil, err
			}
			doc, _, exists, err := ReadLayerLock(paths.CanonicalLock, lockfile.Scope(source.LockScope()))
			if err != nil {
				return nil, nil, nil, err
			}
			if exists {
				current = doc
			}
		}
		for _, decl := range layer.Sources() {
			if decl.Kind == config.V4SourceMarketplace {
				continue
			}
			for _, decision := range decl.Decisions {
				request := decision.Request
				if request == nil || request.Name != name || request.Options.HasAs && request.Options.As != request.Name {
					continue
				}
				kind, ok := skill.ParseKind(request.Kind)
				if !ok {
					continue
				}
				candidates = append(candidates, resolver.ResolvedArtifact{
					Entry:       catalog.Entry{Kind: kind, Name: request.Name, SourceHarness: decl.SourceHarness},
					RegistryURL: decl.URL, RegistryPath: decl.Path, Ref: decl.Ref,
					V4Kind: decl.Kind, Source: source, Required: request.Required,
				})
			}
		}
		for _, marketplaceSource := range layer.MarketplaceSources() {
			for _, request := range marketplaceSource.Requests {
				record, present := marketplacelock.MarketplaceRequestRecord(current, marketplaceSource.URL, request)
				if present && request.Options.Revision != "" && request.Options.Revision != record.Revision {
					return nil, nil, nil, fmt.Errorf("marketplace selection %s requests revision %q, but its lock records %q", request.Locator, request.Options.Revision, record.Revision)
				}
				installedName := request.Name
				if request.Options.HasAs {
					installedName = request.Options.As
				}
				matchesName := request.Name == name || installedName == name
				if !matchesName {
					continue
				}
				if !present {
					missing = append(missing, missingMarketplaceSelection{
						source: source, sourceName: marketplaceSource.Name, url: marketplaceSource.URL, request: request,
					})
					if !request.Required {
						skipped = append(skipped, config.MarketplaceSelectionToSkip{
							Source: source, SourceName: marketplaceSource.Name, Locator: request.Locator,
							URL: marketplaceSource.URL, Registry: request.Registry, Kind: request.MarketplaceKind(),
							Name: request.Name, InstalledName: installedName,
						})
					}
				}
				if kind, ok := skill.ParseKind(request.Kind); ok {
					candidates = append(candidates, resolver.ResolvedArtifact{
						Entry:       catalog.Entry{Kind: kind, Name: installedName},
						RegistryURL: marketplaceSource.URL, RegistryPath: request.Registry,
						Source: source, Required: request.Required, IsMarketplace: true,
						MarketplaceURL: marketplaceSource.URL, MarketplaceAlias: marketplaceSource.Name,
						MarketplaceResourceName: request.Name,
					})
				}
			}
		}
	}
	return candidates, missing, skipped, nil
}

func removalCanBootstrapLockEvidence(err error) bool {
	var lockErr *LockViewError
	if errors.As(err, &lockErr) {
		return lockErr.Code == "lock.missing"
	}
	var validation *config.V4ValidationError
	if errors.As(err, &validation) {
		return validation.Code == "v4.marketplace-lock-required" && validation.Variant == "lock-absent" ||
			validation.Code == "v4.marketplace-lock-mismatch" && (validation.Variant == "" || validation.Variant == "resource-missing" || validation.Variant == "endpoint-missing")
	}
	return config.IsRegistryURLBlockedError(err)
}

func missingMarketplaceSelectionForTarget(target *resolver.ResolvedArtifact, missing []missingMarketplaceSelection) *missingMarketplaceSelection {
	if target == nil || !target.IsMarketplace {
		return nil
	}
	for i := range missing {
		selection := &missing[i]
		installedName := selection.request.Name
		if selection.request.Options.HasAs {
			installedName = selection.request.Options.As
		}
		if selection.source == target.Source &&
			selection.url == target.RegistryURL &&
			selection.request.MarketplaceKind() == skill.KindLabel(target.Kind) &&
			selection.request.Name == target.MarketplaceResourceName &&
			installedName == target.Name {
			return selection
		}
	}
	return nil
}

func registryEntryForResolved(target *resolver.ResolvedArtifact) config.RegistryEntry {
	return config.RegistryEntry{
		URL:           strings.TrimSpace(target.RegistryURL),
		Ref:           strings.TrimSpace(target.Ref),
		Path:          strings.TrimSpace(target.RegistryPath),
		V4Kind:        target.V4Kind,
		SourceHarness: strings.TrimSpace(target.SourceHarness),
	}
}

func editRemovalLayer(repoRoot string, scope Scope, staging *configStagingManager, mutate func(*LayerMutation) error) error {
	destination, err := ScopedConfigPath(repoRoot, scope)
	if err != nil {
		return err
	}
	staged, err := stageConfigPath(staging, destination)
	if err != nil {
		return err
	}
	return EditLayerAtPath(config.LayerTarget{Source: scopeToConfigSource(scope), StagedPath: staged, DeclaringPath: destination}, mutate)
}

func bindRemovalRegistry(m *LayerMutation, entry config.RegistryEntry) (config.SourceBinding, error) {
	binding, found, err := m.LookupRegistry(entry)
	if err != nil || found {
		return binding, err
	}
	return m.EnsureRegistry(entry)
}

func editRemovalSelection(repoRoot string, scope Scope, staging *configStagingManager, entry config.RegistryEntry, kind ir.ResourceKind, name string, operation config.SelectionOperation) error {
	locator := config.ResourceLocator{Kind: kind, Name: name}
	return editRemovalLayer(repoRoot, scope, staging, func(m *LayerMutation) error {
		binding, err := bindRemovalRegistry(m, entry)
		if err != nil {
			return err
		}
		return m.Apply(binding, config.SelectionChange{Operation: operation, Locators: []config.ResourceLocator{locator}})
	})
}

func excludeBoundResource(repoRoot string, scope Scope, staging *configStagingManager, entry config.RegistryEntry, kind ir.ResourceKind, name string) error {
	return editRemovalSelection(repoRoot, scope, staging, entry, kind, name, config.SelectionExclude)
}

// removalDropsInclude reports whether removing name from entry can delete the
// explicit include instead of appending an exclude. An entry that selects by
// policy (default, required, or tags) keeps selecting the resource, so only an
// exclude removes it.
func removalDropsInclude(entry config.RegistryEntry, kind ir.ResourceKind, name string) bool {
	return !entry.Default && !entry.Required && len(entry.Tags) == 0 &&
		slices.Contains(entry.SelectorForKind(kind).Include, name)
}

func removalSelectionOperation(destination string, entry config.RegistryEntry, kind ir.ResourceKind, name string) (config.SelectionOperation, error) {
	rootCfg, err := config.LoadRootConfigFromPath(destination)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return config.SelectionExclude, nil
		}
		return config.SelectionExclude, err
	}
	if rootCfg == nil {
		return config.SelectionExclude, nil
	}
	var rootEntry *config.RegistryEntry
	for i := range rootCfg.Registries {
		candidate := &rootCfg.Registries[i]
		if adHocRegistryEntryMatches(*candidate, entry.URL, entry.Path, entry.Ref, "") {
			rootEntry = candidate
			break
		}
	}
	if rootEntry == nil || !removalDropsInclude(*rootEntry, kind, name) {
		return config.SelectionExclude, nil
	}
	expanded, err := config.LoadConfigFromPath(destination)
	if err != nil {
		return config.SelectionExclude, err
	}
	if expanded != nil {
		if countAdHocRegistryEntries(expanded.Registries, entry.URL, entry.Path, entry.Ref, "") > countAdHocRegistryEntries(rootCfg.Registries, entry.URL, entry.Path, entry.Ref, "") {
			return config.SelectionExclude, nil
		}
		canonical, err := canonicalConfigDestination(destination)
		if err != nil {
			return config.SelectionExclude, err
		}
		// Publication preserves logical layer ownership; loader provenance
		// resolves contained intermediate aliases as well as the final link.
		canonical, err = filepath.EvalSymlinks(canonical)
		if err != nil {
			return config.SelectionExclude, err
		}
		for _, candidate := range expanded.Registries {
			if !adHocRegistryEntryMatches(candidate, entry.URL, entry.Path, entry.Ref, "") {
				continue
			}
			if v4EntryHasIncludedDecision(candidate, canonical, name, kind) {
				return config.SelectionExclude, nil
			}
		}
	}
	return config.SelectionRemoveInclude, nil
}

// v4 merges repeated source bindings, so entry counts alone cannot identify a
// selection that removing the root declaration would reveal from an include.
func v4EntryHasIncludedDecision(entry config.RegistryEntry, canonical, name string, kind ir.ResourceKind) bool {
	for _, decision := range entry.V4Decisions {
		request := decision.Request
		if name != "" && (request == nil || request.Name != name || request.MarketplaceKind() != marketplaceProtocolKind(kind)) {
			continue
		}
		if decision.Provenance.File != "" && decision.Provenance.File != canonical {
			return true
		}
		if request != nil {
			for _, provenance := range request.Provenance {
				if provenance.File != "" && provenance.File != canonical {
					return true
				}
			}
		}
	}
	return false
}

func excludeCollectionMember(repoRoot string, scope Scope, staging *configStagingManager, target *resolver.ResolvedArtifact, name string) error {
	return editRemovalSelection(repoRoot, scope, staging, registryEntryForResolved(target), target.Kind, name, config.SelectionExclude)
}

func removeResource(repoRoot string, scope Scope, staging *configStagingManager, repoCfg *config.Config, target *resolver.ResolvedArtifact, name string, scopeSpecified bool, stillRequired bool) error {
	entry := registryEntryForResolved(target)
	switch scope {
	case ScopeUser:
		destination, err := ScopedConfigPath(repoRoot, scope)
		if err != nil {
			return err
		}
		operation, err := removalSelectionOperation(destination, entry, target.Kind, name)
		if err != nil {
			return err
		}
		if stillRequired {
			operation = config.SelectionExclude
		}
		return editRemovalSelection(repoRoot, scope, staging, entry, target.Kind, name, operation)

	case ScopeLocal:
		return excludeBoundResource(repoRoot, scope, staging, entry, target.Kind, name)

	default:
		if repoCfg == nil {
			return fmt.Errorf("no repo config found; cannot remove %q", name)
		}
		if (!scopeSpecified || target.Source.IsMachineScope()) && !projectExplicitlySelects(repoCfg, *target) && !projectSelectsByTag(repoCfg, *target) {
			return excludeBoundResource(repoRoot, ScopeLocal, staging, entry, target.Kind, name)
		}
		destination, err := ScopedConfigPath(repoRoot, scope)
		if err != nil {
			return err
		}
		operation, err := removalSelectionOperation(destination, entry, target.Kind, name)
		if err != nil {
			return err
		}
		if stillRequired {
			operation = config.SelectionExclude
		}
		return editRemovalSelection(repoRoot, scope, staging, entry, target.Kind, name, operation)
	}
}

// inferRemoveScope returns the scope to use for remove when none is explicitly
// specified by the caller. Machine-scope (org/team/user) resources default to
// ScopeUser so the exclude is written to the user config where it is
// effective. Repo-personal resources default to ScopeLocal; all others
// default to ScopeRepo.
func inferRemoveScope(target resolver.ResolvedArtifact) Scope {
	if target.Source == config.RepoPersonal {
		return ScopeLocal
	}
	if target.Source.IsMachineScope() {
		return ScopeUser
	}
	return ScopeRepo
}

func scopeToConfigSource(scope Scope) config.Source {
	switch scope {
	case ScopeUser:
		return config.UserPersonal
	case ScopeLocal:
		return config.RepoPersonal
	default:
		return config.RepoCommitted
	}
}

// ScopedConfigPath returns the config file path for the given scope.
func ScopedConfigPath(repoRoot string, scope Scope) (string, error) {
	switch scope {
	case ScopeUser:
		return config.GlobalConfigPath()
	case ScopeLocal:
		return config.LocalConfigPath(repoRoot), nil
	default:
		return config.ProjectConfigPath(repoRoot), nil
	}
}

// scopedConfigPath is the unexported version used internally.
func scopedConfigPath(repoRoot string, scope Scope) (string, error) {
	return ScopedConfigPath(repoRoot, scope)
}

func stageConfigPath(staging *configStagingManager, path string) (string, error) {
	if staging == nil {
		return path, nil
	}
	return staging.Path(path)
}

// selectAdHocRegistryEntry resolves one configured entry for --from. An
// omitted path or ref is a wildcard only while it identifies one logical
// location; distinct paths or refs are ambiguous and fail closed.
func selectAdHocRegistryEntry(cfg *config.Config, url, path, ref, localDir string) (config.RegistryEntry, bool, error) {
	if cfg == nil {
		return config.RegistryEntry{}, false, nil
	}
	var matches []config.RegistryEntry
	for _, entry := range cfg.Registries {
		if adHocRegistryEntryMatches(entry, url, path, ref, localDir) {
			matches = append(matches, entry)
		}
	}
	if len(matches) == 0 {
		return config.RegistryEntry{}, false, nil
	}
	first := matches[0]
	for _, entry := range matches[1:] {
		if config.NormalizeRegistryPath(entry.Path) != config.NormalizeRegistryPath(first.Path) || strings.TrimSpace(entry.Ref) != strings.TrimSpace(first.Ref) {
			return config.RegistryEntry{}, false, fmt.Errorf("registry %q matches multiple entries; use --path and --ref to disambiguate", url)
		}
	}
	return first, true, nil
}

// adHocRegistryEntryMatches compares a configured entry with --from
// coordinates. localDir is the ad-hoc registry's absolute bundle directory
// (see adHocLocalDirectory): v4 directory sources are loaded with that
// absolute path, never the relative spelling a user typed.
func adHocRegistryEntryMatches(entry config.RegistryEntry, url, registryPath, ref, localDir string) bool {
	if localDir != "" && entry.V4Kind == config.V4SourceDirectory {
		return sameDirectory(entry.URL, localDir)
	}
	pathOmitted := strings.TrimSpace(registryPath) == ""
	return config.NormalizeGitURL(entry.URL) == config.NormalizeGitURL(url) &&
		(pathOmitted || config.NormalizeRegistryPath(entry.Path) == config.NormalizeRegistryPath(registryPath)) &&
		(strings.TrimSpace(ref) == "" || strings.TrimSpace(entry.Ref) == strings.TrimSpace(ref))
}

// adHocLocalDirectory is the absolute bundle directory of a local --from
// registry resolved against baseDir; "" for remote registries.
func adHocLocalDirectory(entry config.RegistryEntry, baseDir string) string {
	if !entry.IsLocal() {
		return ""
	}
	local, err := entry.ResolveLocalPath(baseDir)
	if err != nil {
		return ""
	}
	absolute, err := filepath.Abs(entry.BundlePath(local))
	if err != nil {
		return ""
	}
	return absolute
}

func sameDirectory(a, b string) bool {
	left, err := os.Stat(a)
	if err != nil {
		return false
	}
	right, err := os.Stat(b)
	return err == nil && os.SameFile(left, right)
}

func countAdHocRegistryEntries(entries []config.RegistryEntry, url, path, ref, localDir string) int {
	count := 0
	for _, entry := range entries {
		if adHocRegistryEntryMatches(entry, url, path, ref, localDir) {
			count++
		}
	}
	return count
}

// validateRegistryScopeBoundary rejects suppressing a machine-scope registry
// (org/team/user) from a repo-local scope (repo/local), where the exclude
// would be silently ineffective. It mirrors config.ValidateScopeBoundary but
// frames the error in terms of the whole registry.
func validateRegistryScopeBoundary(source config.Source, scope Scope, url string) error {
	if err := config.ValidateScopeBoundary(source, scopeToConfigSource(scope)); err != nil {
		var boundaryErr *config.ScopeBoundaryError
		if errors.As(err, &boundaryErr) {
			return fmt.Errorf("cannot exclude registry %q at %s scope: it is managed at %s level. %s",
				url, scope, source, boundaryErr.Suggestion)
		}
		return err
	}
	return nil
}

func resolvedResourceByName(resolved []resolver.ResolvedArtifact, name string, kind ir.ResourceKind, hasKind bool, cfg *config.Config) (*resolver.ResolvedArtifact, error) {
	return resolveResourceMatches(resourceMatches(resolved, name, kind, hasKind), name, cfg)
}

// Early removal must disambiguate authored selections without requiring a
// discoverable catalog: removing a broken collection must remain possible.
func earlyRemovalCandidates(cfg *config.Config, name string) []resolver.ResolvedArtifact {
	if cfg == nil {
		return nil
	}
	var candidates []resolver.ResolvedArtifact
	var hasResource, hasEarly, hasOrganizationResource bool
	for _, entry := range cfg.Registries {
		for _, kind := range config.AllKinds {
			direct, _ := resolver.EffectiveDirectSelectionSources(entry, cfg.Registries, nil, kind, name)
			if !direct {
				continue
			}
			candidates = append(candidates, removalCandidateForEntry(entry, kind, name))
			if kind == ir.KindCollection {
				hasEarly = true
			} else {
				hasResource = true
			}
		}
	}
	marketplaceCandidates := marketplaceRemovalCandidates(cfg, name)
	candidates = append(candidates, marketplaceCandidates...)
	for _, candidate := range marketplaceCandidates {
		hasEarly = true
		hasOrganizationResource = hasOrganizationResource || candidate.Source == config.Organization && candidate.Kind != ir.KindCollection
	}
	// Identify organization resources so their opt-out can be deferred until
	// catalog-selected resources also participate in ambiguity resolution.
	if (!hasResource || !hasEarly) && !hasOrganizationResource {
		return nil
	}
	return candidates
}

func marketplaceRemovalCandidates(cfg *config.Config, name string) []resolver.ResolvedArtifact {
	if cfg == nil {
		return nil
	}
	var candidates []resolver.ResolvedArtifact
	for _, entry := range cfg.Marketplaces {
		for _, pin := range entry.Resources {
			member := !pin.Direct && len(pin.SelectedBy.List()) > 0
			if !marketplacePinNamed(pin, name) || (member && entry.Source != config.Organization) || cfg.MarketplacePinExcluded(entry, pin) {
				continue
			}
			kind, ok := skill.ParseKind(pin.Kind)
			if !ok {
				continue
			}
			candidates = append(candidates, resolver.ResolvedArtifact{
				Entry: catalog.Entry{Kind: kind, Name: name}, Source: entry.Source,
				RegistryURL: entry.URL, RegistryPath: pin.RegistryID, IsMarketplace: true,
			})
		}
	}
	return candidates
}

func removalCandidateForEntry(entry config.RegistryEntry, kind ir.ResourceKind, name string) resolver.ResolvedArtifact {
	return resolver.ResolvedArtifact{
		Entry:          catalog.Entry{Kind: kind, Name: name, SourceHarness: entry.SourceHarness},
		RegistryURL:    entry.URL,
		RegistryPath:   entry.Path,
		Ref:            entry.Ref,
		V4Kind:         entry.V4Kind,
		Source:         entry.Source,
		FilePrecedence: entry.FilePrecedence,
		Required:       entry.Required,
	}
}

// Missing and malformed direct selections are removal targets, not resources
// that can be materialized. Keep them out of the ordinary resolver result.
func removalResourceCandidates(result ResolveResult, name string) []resolver.ResolvedArtifact {
	candidates := slices.Clone(result.Resolved)
	if result.MergedCfg == nil {
		return candidates
	}
	for _, issue := range result.ResolveErrors {
		var missing *resolver.SelectedNotFoundError
		var malformed *resolver.SelectedMalformedError
		var kind ir.ResourceKind
		var selected, url, path, ref, via string
		switch {
		case errors.As(issue, &missing):
			kind, selected, url, path, ref, via = missing.Kind, missing.Name, missing.URL, missing.Path, missing.Ref, missing.Via
		case errors.As(issue, &malformed):
			kind, selected, url, path, ref, via = malformed.Kind, malformed.Name, malformed.URL, malformed.Path, malformed.Ref, malformed.Via
		default:
			continue
		}
		if selected != name || via != "" {
			continue
		}
		// Discovery expands parent roots into sub-bundles. Edit the configured
		// root once, rather than treating each discovered path as a selection.
		for _, entry := range result.MergedCfg.Registries {
			if config.NormalizeGitURL(entry.URL) != config.NormalizeGitURL(url) ||
				!registryPathOwns(entry.Path, path) || entry.Ref != ref {
				continue
			}
			direct, _ := resolver.EffectiveDirectSelectionSources(entry, result.MergedCfg.Registries, result.LocalCfg, kind, name)
			if !direct {
				continue
			}
			candidate := removalCandidateForEntry(entry, kind, name)
			if slices.ContainsFunc(candidates, func(existing resolver.ResolvedArtifact) bool {
				return existing.Kind == kind && existing.Name == name && existing.Source == candidate.Source &&
					existing.RegistryURL == candidate.RegistryURL && registryPathOwns(candidate.RegistryPath, existing.RegistryPath) && existing.Ref == candidate.Ref
			}) {
				continue
			}
			slog.Debug("removal includes undiscoverable explicit selection", "kind", skill.KindLabel(kind), "name", name, "source", entry.Source)
			candidates = append(candidates, candidate)
		}
	}
	return candidates
}

// resolvedResourceByNameInScope narrows a same-kind name lookup to the
// requested installation scope before checking ambiguity. An explicit scope
// with no occurrence is not allowed to fall through to a different scope. The
// sole exception is a machine-owned occurrence targeted from repo/local scope,
// which is retained so ValidateScopeBoundary can return the actionable refusal.
func resolvedResourceByNameInScope(resolved []resolver.ResolvedArtifact, name string, kind ir.ResourceKind, hasKind bool, cfg *config.Config, scope Scope, scopeSpecified bool) (*resolver.ResolvedArtifact, error) {
	matches := resourceMatches(resolved, name, kind, hasKind)
	if scopeSpecified {
		scoped := make([]resolver.ResolvedArtifact, 0, len(matches))
		for _, match := range matches {
			if sourceMatchesRemoveScope(match.Source, scope) {
				scoped = append(scoped, match)
			}
		}
		if len(scoped) == 0 && scope == ScopeLocal {
			// Local scope is an effective exclusion layer for committed repo
			// resources and collection members, without editing their owning
			// selection. Do not mix this fallback with a real local occurrence:
			// an explicit local occurrence must remain the only target.
			for _, match := range matches {
				if match.Source == config.RepoCommitted || (match.Via != "" && !match.Source.IsMachineScope()) {
					scoped = append(scoped, match)
				}
			}
		}
		if len(scoped) > 0 {
			matches = scoped
		} else {
			machineBoundary := scope == ScopeRepo || scope == ScopeLocal
			for _, match := range matches {
				if machineBoundary && match.Source.IsMachineScope() {
					return resolveResourceMatches([]resolver.ResolvedArtifact{match}, name, cfg)
				}
			}
			return nil, nil
		}
	}
	return resolveResourceMatches(matches, name, cfg)
}

func resourceMatches(resolved []resolver.ResolvedArtifact, name string, kind ir.ResourceKind, hasKind bool) []resolver.ResolvedArtifact {
	var matches []resolver.ResolvedArtifact
	for _, candidate := range resolved {
		if candidate.Name != name && (!candidate.IsMarketplace || candidate.MarketplaceResourceName != name) {
			continue
		}
		if hasKind && candidate.Kind != kind {
			continue
		}
		matches = append(matches, candidate)
	}
	return matches
}

func resolveResourceMatches(matches []resolver.ResolvedArtifact, name string, cfg *config.Config) (*resolver.ResolvedArtifact, error) {
	if len(matches) == 0 {
		return nil, nil
	}
	if len(matches) == 1 {
		return &matches[0], nil
	}
	// Multiple matches: report the *right* kind of ambiguity.
	//   - Different resource kinds share the name (e.g. a skill and a command):
	//     --kind disambiguates.
	//   - Same kind, enabled from multiple config layers (e.g. the same skill
	//     enabled at both user and local scope): --kind cannot help — the
	//     caller must pick a layer with --scope (naming the entry with
	//     --from/--path).
	if labels := distinctKindLabels(matches); len(labels) > 1 {
		return nil, fmt.Errorf("resource %q is ambiguous across kinds (%s); rerun with --kind", name, strings.Join(labels, ", "))
	}
	return nil, ambiguousRegistryError(name, matches, cfg)
}

func sourceMatchesRemoveScope(source config.Source, scope Scope) bool {
	switch scope {
	case ScopeUser:
		return source.IsMachineScope()
	case ScopeLocal:
		return source == config.RepoPersonal
	default:
		return source == config.RepoCommitted || source == config.SourceUnset
	}
}

// distinctKindLabels returns the sorted, de-duplicated set of kind labels
// present in matches. A length > 1 means the ambiguity spans resource kinds
// (resolvable with --kind); a length of 1 means every match is the same kind.
func distinctKindLabels(matches []resolver.ResolvedArtifact) []string {
	seen := make(map[string]struct{}, len(matches))
	labels := make([]string, 0, len(matches))
	for _, match := range matches {
		label := skill.KindLabel(match.Kind)
		if _, ok := seen[label]; ok {
			continue
		}
		seen[label] = struct{}{}
		labels = append(labels, label)
	}
	slices.Sort(labels)
	return labels
}

// ambiguousRegistryError builds an actionable error for the case where a single
// resource name+kind is enabled from more than one config layer. It prints a
// ready-to-run remove invocation per candidate, choosing the --scope that makes
// the removal effective and the *configured* (raw) registry --from/--path the
// user actually wrote — not the artifact's resolved sub-bundle path, which may
// be a deeper discovered directory that matches no config entry.
func ambiguousRegistryError(name string, matches []resolver.ResolvedArtifact, cfg *config.Config) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %q is enabled from multiple config layers; re-run with the --scope for the copy you want to remove:",
		skill.KindLabel(matches[0].Kind), name)
	seen := make(map[string]struct{}, len(matches))
	for _, match := range matches {
		url, path, ref := owningRegistryEntry(cfg, match)
		if match.IsMarketplace {
			// A Marketplace endpoint is selected by URL alone; --ref and
			// --path describe Git and directory sources.
			url, path, ref = match.RegistryURL, "", ""
		}
		var line strings.Builder
		fmt.Fprintf(&line, "\n  --scope %s --from %q", inferRemoveScope(match), url)
		if r := strings.TrimSpace(ref); r != "" {
			fmt.Fprintf(&line, " --ref %q", r)
		}
		if p := strings.TrimSpace(path); p != "" {
			fmt.Fprintf(&line, " --path %q", p)
		}
		fmt.Fprintf(&line, "   (%s)", match.Source)
		s := line.String()
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		b.WriteString(s)
	}
	return errors.New(b.String())
}

// owningRegistryEntry maps a resolved artifact back to the configured (raw)
// registry entry that produced it, returning that entry's url, path, and ref.
// A parent entry (e.g. path "teams/pm/plugins" with default:true) expands into
// per-sub-bundle artifacts whose RegistryPath is the deeper discovered path
// (e.g. "teams/pm/plugins/pm-data-analytics"); the raw path the user can pass
// to --from/--path is the parent, so we pick the most specific configured entry
// whose path owns the artifact's path. When the same URL+path is configured in
// multiple layers, prefer the entry whose Source matches the artifact's Source
// so the suggested --scope/--path/--ref describe the layer that actually
// produced this copy — otherwise the hint could point at a sibling layer's ref.
// Falls back to the artifact's own values when cfg is nil or no configured
// entry owns it.
func owningRegistryEntry(cfg *config.Config, m resolver.ResolvedArtifact) (url, path, ref string) {
	url, path, ref = m.RegistryURL, m.RegistryPath, m.Ref
	if cfg == nil {
		return url, path, ref
	}
	nu := config.NormalizeGitURL(strings.TrimSpace(m.RegistryURL))
	bestLen := -1
	bestSourceMatch := false
	for _, entry := range cfg.Registries {
		if config.NormalizeGitURL(strings.TrimSpace(entry.URL)) != nu {
			continue
		}
		ep := strings.TrimSpace(entry.Path)
		if !registryPathOwns(ep, strings.TrimSpace(m.RegistryPath)) {
			continue
		}
		// Prefer an entry from the artifact's own config layer. Once a
		// source-matching entry is found, ignore non-matching ones; the first
		// source match resets the path-specificity search among that layer.
		sourceMatch := entry.Source == m.Source
		if bestSourceMatch && !sourceMatch {
			continue
		}
		if sourceMatch && !bestSourceMatch {
			bestSourceMatch = true
			bestLen = -1
		}
		if len(ep) > bestLen { // prefer the most specific owning entry path
			bestLen = len(ep)
			url, path, ref = entry.URL, entry.Path, entry.Ref
		}
	}
	return url, path, ref
}

// resolvedResourceInRegistry finds a resolved artifact by name (and optional
// kind) restricted to a single registry entry identified by url (+ optional
// path). The --from remove path uses this so the user-supplied --from/--path
// flags actually narrow the lookup: a resource that resolves from several
// registry entries or config layers is no longer spuriously "ambiguous" once a
// specific entry is named. When multiple same-kind artifacts still match the
// same entry (e.g. the resource is enabled at more than one scope for that
// entry) the first is returned — they refer to the same underlying resource,
// so Required status and Kind are identical. When --kind was NOT supplied and
// the matches span multiple kinds (e.g. a skill and a command sharing a name in
// the same entry), an error is returned so the caller asks for --kind rather
// than silently disabling an arbitrary kind.
func resolvedResourceInRegistry(resolved []resolver.ResolvedArtifact, name string, kind ir.ResourceKind, hasKind bool, url, path string) (*resolver.ResolvedArtifact, error) {
	return resolvedResourceInRegistryWithRef(resolved, name, kind, hasKind, url, path, "", false)
}

func resolvedResourceInRegistryAtRef(resolved []resolver.ResolvedArtifact, name string, kind ir.ResourceKind, hasKind bool, url, path, ref string) (*resolver.ResolvedArtifact, error) {
	return resolvedResourceInRegistryWithRef(resolved, name, kind, hasKind, url, path, ref, true)
}

func resolvedResourceInRegistryWithRef(resolved []resolver.ResolvedArtifact, name string, kind ir.ResourceKind, hasKind bool, url, path, ref string, requireRef bool) (*resolver.ResolvedArtifact, error) {
	nu := config.NormalizeGitURL(strings.TrimSpace(url))
	wantPath := strings.TrimSpace(path)
	wantRef := strings.TrimSpace(ref)
	var matches []resolver.ResolvedArtifact
	for i := range resolved {
		candidate := resolved[i]
		if candidate.Name != name {
			continue
		}
		if hasKind && candidate.Kind != kind {
			continue
		}
		if config.NormalizeGitURL(strings.TrimSpace(candidate.RegistryURL)) != nu {
			continue
		}
		if requireRef && strings.TrimSpace(candidate.Ref) != wantRef {
			continue
		}
		if !registryPathOwns(wantPath, candidate.RegistryPath) {
			continue
		}
		matches = append(matches, candidate)
	}
	if len(matches) == 0 {
		return nil, nil
	}
	if labels := distinctKindLabels(matches); !hasKind && len(labels) > 1 {
		return nil, fmt.Errorf("%q is ambiguous across kinds (%s); rerun with --kind", name, strings.Join(labels, ", "))
	}
	return &matches[0], nil
}

// registryPathOwns reports whether the configured registry entry path
// entryPath "owns" an artifact discovered at artifactPath. An empty entryPath
// matches everything (URL-only targeting). Otherwise the artifact belongs to
// the entry when its path equals entryPath or lives beneath it — the resolver
// records the discovered sub-bundle path on an artifact, which can be deeper
// than the configured entry path (e.g. entry "teams/pm/plugins" discovers
// "teams/pm/plugins/pm-data-analytics").
func registryPathOwns(entryPath, artifactPath string) bool {
	ep := config.NormalizeRegistryPath(entryPath)
	if ep == "" {
		return true
	}
	ap := config.NormalizeRegistryPath(artifactPath)
	return ap == ep || strings.HasPrefix(ap, ep+"/")
}

func projectExplicitlySelects(cfg *config.Config, target resolver.ResolvedArtifact) bool {
	if cfg == nil {
		return false
	}
	if target.Kind == ir.KindPlugin {
		for _, entry := range cfg.Registries {
			if strings.TrimSpace(entry.URL) != strings.TrimSpace(target.RegistryURL) ||
				config.NormalizeRegistryPath(entry.Path) != config.NormalizeRegistryPath(target.RegistryPath) ||
				strings.TrimSpace(entry.Ref) != strings.TrimSpace(target.Ref) {
				continue
			}
			for _, decision := range entry.V4Decisions {
				if decision.Action == config.V4SelectionExplicit && decision.Request != nil &&
					decision.Request.Kind == "plugin" && decision.Request.Name == target.Name {
					return true
				}
			}
		}
		return false
	}
	if stringListContains(configResourcesForKind(cfg, target.Kind), target.Name) {
		return true
	}
	for _, entry := range cfg.Registries {
		if strings.TrimSpace(entry.URL) == strings.TrimSpace(target.RegistryURL) && stringListContains(entryResourcesForKind(entry, target.Kind), target.Name) {
			return true
		}
	}
	return false
}

func configResourcesForKind(cfg *config.Config, kind ir.ResourceKind) []string {
	var out []string
	for _, entry := range cfg.Registries {
		out = append(out, entryResourcesForKind(entry, kind)...)
	}
	return out
}

func entryResourcesForKind(entry config.RegistryEntry, kind ir.ResourceKind) []string {
	return entry.SelectorForKind(kind).Include
}

func projectSelectsByTag(cfg *config.Config, target resolver.ResolvedArtifact) bool {
	if cfg == nil {
		return false
	}
	for _, entry := range cfg.Registries {
		if strings.TrimSpace(entry.URL) != strings.TrimSpace(target.RegistryURL) {
			continue
		}
		tags := cfg.Tags
		if entry.Tags != nil {
			tags = entry.Tags
		}
		if config.HasMatchingTag(target.Tags, tags) {
			return true
		}
	}
	return false
}

func stringListContains(values []string, wanted string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) == strings.TrimSpace(wanted) {
			return true
		}
	}
	return false
}

// removeFromAdHoc handles the --from code path for remove.
// With a name: remove the resource from the --from registry entry.
// Without a name: remove the entire registry entry from the config.
func removeFromAdHoc(ctx context.Context, opts RemoveOptions, fromURL string) (*RemoveResult, error) {
	repoRoot := opts.RepoRoot
	ws, err := removeWorkspace(opts)
	if err != nil {
		return nil, err
	}

	// Resolve web URLs into git URL + ref + path. Explicit flags win.
	rawFromURL := fromURL
	resolvedURL, resolvedRef, resolvedPath, _ := ResolveFromURL(fromURL, opts.FromRef, opts.FromPath)
	fromURL = resolvedURL
	fromRef := resolvedRef
	fromPath := resolvedPath

	// Validate the --from URL against the effective allowlist before
	// writing to config or fetching anything. Blocked-registry errors are
	// ignored on remove: a registry that was previously allowed and is now
	// blocked by a tightened allowed_registries policy must still be removable.
	syntheticEntry := config.RegistryEntry{URL: fromURL, Ref: fromRef, Path: fromPath}
	ec := LoadEffective(ctx, ConfigLoadOnline, config.LoadEffectiveOptions{RepoRoot: ws.RepoRoot(), LocalConfigDir: ws.LocalConfigDir()}, nil)
	if len(ec.Errors) > 0 && !config.OnlyRegistryURLBlockedErrors(ec.Errors) {
		if name := strings.TrimSpace(opts.ResourceName); name != "" {
			if result, handled, removeErr := removeMissingMarketplaceSelection(ctx, opts, ws, name, errors.Join(ec.Errors...)); handled {
				return result, removeErr
			}
		}
		return nil, errors.Join(ec.Errors...)
	}
	if name := strings.TrimSpace(opts.ResourceName); name != "" {
		if marketplaceCfg, ok, err := marketplaceRemovalSource(ec.Merged, opts); ok {
			if err != nil {
				return nil, err
			}
			// Like other --from removals, an omitted scope means repo scope.
			opts.ScopeSpecified = true
			candidates := earlyRemovalCandidates(marketplaceCfg, name)
			candidates = slices.DeleteFunc(candidates, func(candidate resolver.ResolvedArtifact) bool { return !candidate.IsMarketplace })
			if _, err := resolvedResourceByNameInScope(candidates, name, opts.Kind, opts.HasKind, marketplaceCfg, opts.Scope, true); err != nil {
				return nil, err
			}
			if result, handled, err := removeMarketplaceSelection(ctx, opts, marketplaceCfg, name); handled {
				return result, err
			}
			return nil, fmt.Errorf("%w: marketplace endpoint %q has no direct selection named %q", ErrMarketplaceRemoveNotSelected, strings.TrimSpace(opts.FromURL), name)
		}
	}
	if err := config.ValidateRegistryURLs([]config.RegistryEntry{syntheticEntry}, ec.Allowed); err != nil && !config.IsRegistryURLBlockedError(err) {
		return nil, err
	}

	// Determine the config file to modify.
	configPath, err := ScopedConfigPath(repoRoot, opts.Scope)
	if err != nil {
		return nil, fmt.Errorf("resolve config path: %w", err)
	}

	// Load only the target root to decide whether the entry is defined there;
	// included entries belong to their included files and must not be edited.
	cfg, err := config.LoadRootConfigFromPath(configPath)
	if err != nil {
		return nil, fmt.Errorf("load config %q: %w", configPath, err)
	}
	// The merged config finds entries defined by includes or lower layers. A
	// missing --path/--ref may identify one entry, but never silently selects
	// among distinct paths or refs.
	mergedCfg, _, _, err := loadRemoveConfig(ctx, ws)
	if err != nil {
		return nil, err
	}
	// install --from may have stored the HTTPS fallback of a web URL.
	fromURL = configuredWebURLForm(cfg, mergedCfg, scopeToConfigSource(opts.Scope), rawFromURL, fromURL, fromPath, fromRef)
	localDir := adHocLocalDirectory(syntheticEntry, repoRoot)
	mergedEntry, entryInMerged, err := selectAdHocRegistryEntry(mergedCfg, fromURL, fromPath, fromRef, localDir)
	if err != nil {
		return nil, err
	}
	var rootEntries []config.RegistryEntry
	if cfg != nil {
		rootEntries = cfg.Registries
	}
	targetEntry, entryInTarget, err := selectAdHocRegistryEntry(&config.Config{Registries: rootEntries}, fromURL, fromPath, fromRef, localDir)
	if err != nil {
		return nil, err
	}
	// If --path was omitted, carry the uniquely selected entry's path into all
	// mutations. This is especially important for URL-only removal of a local
	// path alias and prevents a root entry from being edited instead.
	selectedPath := fromPath
	if selectedPath == "" && entryInMerged {
		selectedPath = strings.TrimSpace(mergedEntry.Path)
	} else if selectedPath == "" && entryInTarget {
		selectedPath = strings.TrimSpace(targetEntry.Path)
	}
	requiresShadow := entryInMerged && countAdHocRegistryEntries(mergedCfg.Registries, fromURL, fromPath, fromRef, localDir) > countAdHocRegistryEntries(rootEntries, fromURL, fromPath, fromRef, localDir)
	if entryInMerged && !requiresShadow {
		canonical, err := canonicalConfigDestination(configPath)
		if err != nil {
			return nil, err
		}
		canonical, err = filepath.EvalSymlinks(canonical)
		if err != nil {
			return nil, err
		}
		for _, entry := range mergedCfg.Registries {
			if adHocRegistryEntryMatches(entry, fromURL, fromPath, fromRef, localDir) && v4EntryHasIncludedDecision(entry, canonical, "", ir.KindSkill) {
				requiresShadow = true
				break
			}
		}
	}
	// Prefer the defining layer's ref when writing a shadow entry, so git
	// shadow entries pass ref-required validation even if the user omitted --ref.
	shadowRef := fromRef
	if entryInMerged && strings.TrimSpace(mergedEntry.Ref) != "" {
		shadowRef = mergedEntry.Ref
	}
	declaringPath := configPath
	configPath, err = stageConfigPath(opts.configStaging, configPath)
	if err != nil {
		return nil, err
	}
	layer := config.LayerTarget{Source: scopeToConfigSource(opts.Scope), StagedPath: configPath, DeclaringPath: declaringPath}
	editRemoveLayer := func(mutate func(*LayerMutation) error) error {
		return EditLayerAtPath(layer, mutate)
	}

	// An empty name targets the registry.
	name := strings.TrimSpace(opts.ResourceName)
	if name == "" {
		if requiresShadow {
			if err := validateRegistryScopeBoundary(mergedEntry.Source, opts.Scope, fromURL); err != nil {
				return nil, err
			}
			entry := removalEditEntry(mergedEntry, fromURL, selectedPath, shadowRef)
			if err := editRemoveLayer(func(m *LayerMutation) error {
				binding, err := m.EnsureRegistry(entry)
				if err != nil {
					return err
				}
				return m.Apply(binding, config.SelectionChange{Operation: config.SelectionExcludeAll})
			}); err != nil {
				return nil, fmt.Errorf("exclude registry in %s config: %w", opts.Scope, err)
			}
			if err := syncAfterRemove(ctx, opts, WithIgnoreBlockedRegistries()); err != nil {
				return nil, err
			}
			return &RemoveResult{ExcludedRegistry: true, ExcludedURL: fromURL, ExcludedScope: opts.Scope}, nil
		}
		// Registry is defined at this scope (and not inherited from below):
		// deleting the entry fully removes it.
		if entryInTarget {
			entry := removalEditEntry(targetEntry, fromURL, selectedPath, shadowRef)
			if err := editRemoveLayer(func(m *LayerMutation) error {
				binding, found, err := m.LookupRegistry(entry)
				if err != nil {
					return err
				}
				if !found {
					return fmt.Errorf("registry %q is not declared in target config", entry.URL)
				}
				return m.RemoveSource(binding)
			}); err != nil {
				return nil, fmt.Errorf("remove registry entry from %s config: %w", opts.Scope, err)
			}
			if err := syncAfterRemove(ctx, opts, WithIgnoreBlockedRegistries()); err != nil {
				return nil, err
			}
			return &RemoveResult{RemovedRegistry: true}, nil
		}
		return nil, fmt.Errorf("registry entry for %q (path=%q) not found in any config; nothing to remove", fromURL, selectedPath)
	}

	// With a name: remove the resource from the --from registry entry. The
	// entry may live in the target config (delete from include / add exclude)
	// or in a lower layer (write a shadow exclude). Either way it must exist
	// somewhere; otherwise it's a typo.
	if !entryInTarget && !entryInMerged {
		return nil, fmt.Errorf("registry entry for %q (path=%q) not found in any config", fromURL, fromPath)
	}

	// Scope a named --from collection to the one selected URL/path/ref entry.
	// The entry lookup above has already failed closed on ambiguous paths/refs.
	collectionEntryInTarget := entryInTarget
	collectionMergedEntry, collectionEntryInMerged := mergedEntry, entryInMerged
	if !opts.HasKind {
		lookupURL := mergedEntry.URL
		if entryInTarget {
			lookupURL = targetEntry.URL
		}
		if _, err := resolvedResourceInRegistryAtRef(earlyRemovalCandidates(mergedCfg, name), name, opts.Kind, false, lookupURL, selectedPath, shadowRef); err != nil {
			return nil, err
		}
	}
	if (!opts.HasKind || opts.Kind == ir.KindCollection) && collectionEntryInMerged && collectionSelectedInEntry(collectionMergedEntry, name) {
		if collectionRequiredInRegistry(mergedCfg, name, collectionMergedEntry) {
			return nil, fmt.Errorf("collection %q is required and cannot be removed", name)
		}
		if !collectionEntryInTarget && collectionEntryInMerged {
			if err := validateRegistryScopeBoundary(collectionMergedEntry.Source, opts.Scope, fromURL); err != nil {
				return nil, err
			}
		}
		collectionShadowRef := fromRef
		if collectionEntryInMerged && strings.TrimSpace(collectionMergedEntry.Ref) != "" {
			collectionShadowRef = collectionMergedEntry.Ref
		}
		collectionEditEntry := collectionMergedEntry
		if collectionEntryInTarget {
			collectionEditEntry = targetEntry
		}
		collectionEditEntry = removalEditEntry(collectionEditEntry, fromURL, selectedPath, collectionShadowRef)
		if err := editRemoveLayer(func(m *LayerMutation) error {
			binding, err := bindRemovalRegistry(m, collectionEditEntry)
			if err != nil {
				return err
			}
			return m.Apply(binding, config.SelectionChange{Operation: config.SelectionExclude, Locators: []config.ResourceLocator{{Kind: ir.KindCollection, Name: name}}})
		}); err != nil {
			return nil, err
		}
		if err := syncAfterRemove(ctx, opts, WithIgnoreBlockedRegistries()); err != nil {
			return nil, err
		}
		return &RemoveResult{RemovedName: name, IsCollection: true}, nil
	}

	// Check required status. Scope the lookup to the --from registry entry so
	// the user-supplied --from/--path disambiguate a resource that resolves
	// from several entries or config layers (otherwise a same-kind, multi-layer
	// resource like a skill enabled at both user and repo scope would be
	// reported as spuriously "ambiguous" even though --from already names the
	// entry to operate on).
	resolvedResult := Resolve(ctx, ResolveOptions{Workspace: ws, IgnoreBlockedRegistries: true, SkipInventory: true, ReadOnlyExactLocks: true})
	if len(resolvedResult.Errors) > 0 {
		return nil, errors.Join(resolvedResult.Errors...)
	}
	var target *resolver.ResolvedArtifact
	candidates := removalResourceCandidates(resolvedResult, name)
	lookupURL := mergedEntry.URL
	if entryInTarget {
		lookupURL = targetEntry.URL
	}
	if strings.TrimSpace(fromRef) != "" {
		target, err = resolvedResourceInRegistryAtRef(candidates, name, opts.Kind, opts.HasKind, lookupURL, selectedPath, fromRef)
	} else {
		target, err = resolvedResourceInRegistry(candidates, name, opts.Kind, opts.HasKind, lookupURL, selectedPath)
	}
	if err != nil {
		return nil, err
	}
	if target != nil && target.Required {
		return nil, fmt.Errorf("%s %q is required and cannot be removed", skill.KindLabel(target.Kind), name)
	}

	// Use the resolved kind (not opts.Kind) so non-skill resources are
	// excluded from the correct selector when --kind is omitted.
	resolvedKind := opts.Kind
	if target != nil {
		resolvedKind = target.Kind
	}
	cleanupOnly := config.OnlyRegistryURLBlockedErrors(ec.Errors) && blockedOwnedRemovalKind(resolvedKind)

	// Cross-layer named exclude: when the entry lives only in a lower layer,
	// validate that suppressing it at this scope is meaningful (a local/repo
	// scope cannot suppress a machine-scope registry).
	if !entryInTarget {
		boundarySource := mergedEntry.Source
		if target != nil {
			boundarySource = target.Source
		}
		if err := validateRegistryScopeBoundary(boundarySource, opts.Scope, fromURL); err != nil {
			return nil, err
		}
	}
	var cleanup *ownedRemovalPreparation
	if cleanupOnly {
		if target == nil {
			return nil, fmt.Errorf("%w: blocked cleanup target is unresolved", materialize.ErrOwnedCleanupUnsupported)
		}
		cleanup, err = prepareBlockedOwnedRemoval(ctx, opts, ec, *target, name, fromURL, selectedPath, shadowRef, resolvedKind)
		if err != nil {
			return nil, err
		}
		defer cleanup.release()
	}

	// Remove the resource from the specific registry entry. shadowRef ensures a
	// newly created shadow entry (cross-layer case) passes ref-required
	// validation for git registries.
	editEntry := mergedEntry
	if entryInTarget {
		editEntry = targetEntry
	}
	editEntry = removalEditEntry(editEntry, fromURL, selectedPath, shadowRef)
	operation := config.SelectionExclude
	stillRequired := target != nil && len(target.RequiredBy) > 0 && mergedCfg.RequiresExpansionEnabled()
	if entryInTarget && !requiresShadow && !stillRequired && removalDropsInclude(editEntry, resolvedKind, name) {
		operation = config.SelectionRemoveInclude
	}
	if err := editRemoveLayer(func(m *LayerMutation) error {
		binding, err := bindRemovalRegistry(m, editEntry)
		if err != nil {
			return err
		}
		return m.Apply(binding, config.SelectionChange{Operation: operation, Locators: []config.ResourceLocator{{Kind: resolvedKind, Name: name}}})
	}); err != nil {
		return nil, err
	}
	if cleanup != nil {
		if err := cleanup.commit(opts); err != nil {
			return nil, err
		}
		return &RemoveResult{RemovedName: name}, nil
	}

	if err := syncAfterRemove(ctx, opts, WithIgnoreBlockedRegistries()); err != nil {
		return nil, err
	}
	return &RemoveResult{RemovedName: name}, nil
}

func removalEditEntry(entry config.RegistryEntry, url, path, ref string) config.RegistryEntry {
	out := entry
	if strings.TrimSpace(out.URL) == "" {
		out.URL = url
	}
	out.Path = strings.TrimSpace(path)
	if trimmed := strings.TrimSpace(ref); trimmed != "" {
		out.Ref = trimmed
	}
	return out
}

// Stable diagnostic codes for Marketplace removal refusals.
var (
	ErrMarketplaceRemoveUnsupportedQualifier   error = consumerDiagnosticError("marketplace.remove-unsupported-qualifier")
	ErrMarketplaceRemoveNotSelected            error = consumerDiagnosticError("marketplace.remove-not-selected")
	ErrMarketplaceRemoveAmbiguousSource        error = consumerDiagnosticError("marketplace.remove-ambiguous-source")
	ErrMarketplaceRemoveOrganizationCollection error = consumerDiagnosticError("marketplace.remove-organization-collection")
)

// marketplaceRemovalSource narrows named --from removal to a configured
// Marketplace endpoint, preferring entries in the requested scope. It reports
// false for Git and directory sources, whose --from handling is unchanged.
func marketplaceRemovalSource(cfg *config.Config, opts RemoveOptions) (*config.Config, bool, error) {
	fromURL := strings.TrimSpace(opts.FromURL)
	want, err := config.NormalizeMarketplaceURL(fromURL)
	if cfg == nil || err != nil {
		return nil, false, nil
	}
	var matched, scoped []config.MarketplaceEntry
	for _, entry := range cfg.Marketplaces {
		if got, err := config.NormalizeMarketplaceURL(entry.URL); err != nil || got != want {
			continue
		}
		matched = append(matched, entry)
		if sourceMatchesRemoveScope(entry.Source, opts.Scope) {
			scoped = append(scoped, entry)
		}
	}
	if len(matched) == 0 {
		return nil, false, nil
	}
	if strings.TrimSpace(opts.FromRef) != "" || strings.TrimSpace(opts.FromPath) != "" {
		return nil, true, fmt.Errorf("%w: --ref and --path do not apply to Marketplace endpoint %q", ErrMarketplaceRemoveUnsupportedQualifier, fromURL)
	}
	for _, entry := range cfg.Registries {
		if config.NormalizeGitURL(entry.URL) == config.NormalizeGitURL(fromURL) {
			return nil, true, fmt.Errorf("%w: --from %q matches both a Marketplace endpoint and a registry source", ErrMarketplaceRemoveAmbiguousSource, fromURL)
		}
	}
	if len(scoped) > 0 {
		matched = scoped
	}
	slog.Debug("named removal targets Marketplace endpoint", "endpoint", want, "entries", len(matched), "scope", opts.Scope)
	endpoint := *cfg
	endpoint.Marketplaces = matched
	return &endpoint, true, nil
}

// removeMarketplaceSelection removes a direct Marketplace pin or collection
// from cfg. handled is false when cfg has no Marketplace selection named name.
func removeMarketplaceSelection(ctx context.Context, opts RemoveOptions, cfg *config.Config, name string) (*RemoveResult, bool, error) {
	if collection, entry, ok := marketplaceCollectionByName(cfg, name, opts.Kind, opts.HasKind); ok {
		if entry.Source == config.Organization {
			if entry.Required {
				return nil, true, fmt.Errorf("collection %q is required and managed externally", name)
			}
			return nil, true, fmt.Errorf("%w: collection %q is managed externally; exclude individual optional members with 'agent-marketplace remove <member> --scope user' instead", ErrMarketplaceRemoveOrganizationCollection, name)
		}
		effective := opts.Scope
		if !opts.ScopeSpecified {
			effective = inferMarketplaceRemoveScope(entry.Source)
		}
		configPath, err := scopedConfigPath(opts.RepoRoot, effective)
		if err != nil {
			return nil, true, fmt.Errorf("resolve config path: %w", err)
		}
		if _, err := MutateMarketplaceLayer(ctx, opts.RepoRoot, opts.RepoRoot, configPath, scopeToConfigSource(effective), func(m *MarketplaceLayerMutation) error {
			return m.RemoveCollection(entry, collection)
		}, func() ([]error, error) {
			return nil, syncAfterRemove(ctx, opts)
		}); err != nil {
			return nil, true, err
		}
		return &RemoveResult{RemovedName: name, IsCollection: true}, true, nil
	}

	if pin, entry, matches := marketplaceDirectPinMatches(cfg, name, opts.Kind, opts.HasKind); matches > 1 {
		return nil, true, marketplacePinAmbiguousError(name, matches)
	} else if matches == 1 {
		if entry.Source == config.Organization {
			result, err := excludeOrganizationMarketplacePin(ctx, opts, entry, pin, name)
			return result, true, err
		}
		effective := opts.Scope
		if !opts.ScopeSpecified {
			effective = inferMarketplaceRemoveScope(entry.Source)
		}
		if err := config.ValidateScopeBoundary(entry.Source, scopeToConfigSource(effective)); err != nil {
			return nil, true, err
		}
		configPath, err := scopedConfigPath(opts.RepoRoot, effective)
		if err != nil {
			return nil, true, fmt.Errorf("resolve config path: %w", err)
		}
		if _, err := MutateMarketplaceLayer(ctx, opts.RepoRoot, opts.RepoRoot, configPath, scopeToConfigSource(effective), func(m *MarketplaceLayerMutation) error {
			return m.RemoveDirectPin(entry, pin)
		}, func() ([]error, error) {
			return nil, syncAfterRemove(ctx, opts)
		}); err != nil {
			return nil, true, err
		}
		return &RemoveResult{RemovedName: name}, true, nil
	}

	if pin, entry, matches := marketplaceRequiresHeldPinMatches(cfg, name, opts.Kind, opts.HasKind); matches > 1 {
		return nil, true, marketplacePinAmbiguousError(name, matches)
	} else if matches == 1 {
		if entry.Source == config.Organization {
			result, err := excludeOrganizationMarketplacePin(ctx, opts, entry, pin, name)
			return result, true, err
		}
		effective := opts.Scope
		if !opts.ScopeSpecified {
			effective = inferMarketplaceRemoveScope(entry.Source)
		}
		if err := config.ValidateScopeBoundary(entry.Source, scopeToConfigSource(effective)); err != nil {
			return nil, true, err
		}
		configPath, err := scopedConfigPath(opts.RepoRoot, effective)
		if err != nil {
			return nil, true, fmt.Errorf("resolve config path: %w", err)
		}
		// The exact exclusion is written only when expansion is enabled. It
		// goes into the layer being mutated: a requires-held pin comes from
		// that layer's lock, so the layer acquires the Marketplace and its
		// exclusions take effect.
		exclude := cfg.RequiresExpansionEnabled()
		if _, err := MutateMarketplaceLayer(ctx, opts.RepoRoot, opts.RepoRoot, configPath, scopeToConfigSource(effective), func(m *MarketplaceLayerMutation) error {
			return m.RemoveRequiresHeldPin(entry, pin, exclude)
		}, func() ([]error, error) {
			return nil, syncAfterRemove(ctx, opts)
		}); err != nil {
			return nil, true, err
		}
		return &RemoveResult{RemovedName: name}, true, nil
	}

	if pin, entry, ok := marketplaceCollectionOnlyPinByName(cfg, name, opts.Kind, opts.HasKind); ok {
		if entry.Source == config.Organization {
			result, err := excludeOrganizationMarketplacePin(ctx, opts, entry, pin, name)
			return result, true, err
		}
		collectionName := "an explicitly selected collection"
		if selections := pin.SelectedBy.List(); len(selections) > 0 {
			collectionName = selections[0].Name
		}
		return nil, true, fmt.Errorf("marketplace %s %q is selected only through collection %s; remove that collection instead", pin.Kind, name, collectionName)
	}
	return nil, false, nil
}

func excludeOrganizationMarketplacePin(ctx context.Context, opts RemoveOptions, entry config.MarketplaceEntry, pin config.MarketplaceResourcePin, name string) (*RemoveResult, error) {
	if entry.Required {
		return nil, fmt.Errorf("marketplace %s %q is required and managed externally", pin.Kind, name)
	}
	effective := opts.Scope
	if !opts.ScopeSpecified {
		effective = ScopeUser
	}
	if err := config.ValidateScopeBoundary(entry.Source, scopeToConfigSource(effective)); err != nil {
		var boundary *config.ScopeBoundaryError
		if errors.As(err, &boundary) {
			return nil, fmt.Errorf("%w. %s", err, boundary.Suggestion)
		}
		return nil, err
	}
	slog.Debug("excluding optional organization Marketplace resource", "endpoint", entry.URL, "registry", pin.RegistrySlug, "kind", pin.Kind, "name", pin.Name, "scope", effective)
	if err := editRemovalLayer(opts.RepoRoot, effective, opts.configStaging, func(m *LayerMutation) error {
		binding, err := m.EnsureMarketplaceSource(entry.URL)
		if err != nil {
			return err
		}
		return m.ExcludeMarketplacePin(binding, pin)
	}); err != nil {
		return nil, err
	}
	if err := syncAfterRemove(ctx, opts); err != nil {
		return nil, err
	}
	result := &RemoveResult{RemovedName: name, InferredUserScope: !opts.ScopeSpecified}
	if selections := pin.SelectedBy.List(); !pin.Direct && len(selections) > 0 {
		result.CollectionVia = "collection:" + selections[0].Name
	}
	return result, nil
}

func marketplaceCollectionByName(cfg *config.Config, name string, kind ir.ResourceKind, hasKind bool) (config.MarketplaceResourcePin, config.MarketplaceEntry, bool) {
	if cfg == nil || (hasKind && marketplaceProtocolKind(kind) != "collection") {
		return config.MarketplaceResourcePin{}, config.MarketplaceEntry{}, false
	}
	var found config.MarketplaceResourcePin
	var foundEntry config.MarketplaceEntry
	count := 0
	for _, entry := range cfg.Marketplaces {
		for _, pin := range entry.Resources {
			if pin.Kind == "collection" && pin.Name == strings.TrimSpace(name) {
				found, foundEntry, count = pin, entry, count+1
			}
		}
	}
	return found, foundEntry, count == 1
}

func marketplaceDirectPinByName(cfg *config.Config, name string, kind ir.ResourceKind, hasKind bool) (config.MarketplaceResourcePin, config.MarketplaceEntry, bool) {
	pin, entry, count := marketplaceDirectPinMatches(cfg, name, kind, hasKind)
	return pin, entry, count == 1
}

func marketplacePinAmbiguousError(name string, matches int) error {
	return fmt.Errorf("%q matches %d Marketplace pins by local or canonical name; remove by an unambiguous installed name", name, matches)
}

func marketplaceDirectPinMatches(cfg *config.Config, name string, kind ir.ResourceKind, hasKind bool) (config.MarketplaceResourcePin, config.MarketplaceEntry, int) {
	if cfg == nil {
		return config.MarketplaceResourcePin{}, config.MarketplaceEntry{}, 0
	}
	var found config.MarketplaceResourcePin
	var foundEntry config.MarketplaceEntry
	count := 0
	for _, entry := range cfg.Marketplaces {
		for _, pin := range entry.Resources {
			if pin.Kind == "collection" || !marketplacePinNamed(pin, name) || cfg.MarketplacePinExcluded(entry, pin) {
				continue
			}
			if hasKind && marketplaceProtocolKind(kind) != pin.Kind {
				continue
			}
			if !pin.Direct && (len(pin.SelectedBy.List()) > 0 || len(pin.RequiresEdges.List()) > 0) {
				continue
			}
			found, foundEntry, count = pin, entry, count+1
		}
	}
	return found, foundEntry, count
}

func marketplacePinNamed(pin config.MarketplaceResourcePin, name string) bool {
	name = strings.TrimSpace(name)
	return pin.Name == name || marketplaceInstalledName(pin) == name
}

func marketplaceCollectionOnlyPinByName(cfg *config.Config, name string, kind ir.ResourceKind, hasKind bool) (config.MarketplaceResourcePin, config.MarketplaceEntry, bool) {
	if cfg == nil {
		return config.MarketplaceResourcePin{}, config.MarketplaceEntry{}, false
	}
	for _, entry := range cfg.Marketplaces {
		for _, pin := range entry.Resources {
			if pin.Kind == "collection" || !marketplacePinNamed(pin, name) || cfg.MarketplacePinExcluded(entry, pin) {
				continue
			}
			if hasKind && marketplaceProtocolKind(kind) != pin.Kind {
				continue
			}
			if !pin.Direct && len(pin.SelectedBy.List()) > 0 {
				return pin, entry, true
			}
		}
	}
	return config.MarketplaceResourcePin{}, config.MarketplaceEntry{}, false
}

// marketplaceRequiresHeldPinMatches counts the pins held only through
// requires edges whose name or installed name matches. Such pins are
// lock-derived prerequisite selections, never collection members.
func marketplaceRequiresHeldPinMatches(cfg *config.Config, name string, kind ir.ResourceKind, hasKind bool) (config.MarketplaceResourcePin, config.MarketplaceEntry, int) {
	if cfg == nil {
		return config.MarketplaceResourcePin{}, config.MarketplaceEntry{}, 0
	}
	var found config.MarketplaceResourcePin
	var foundEntry config.MarketplaceEntry
	count := 0
	for _, entry := range cfg.Marketplaces {
		for _, pin := range entry.Resources {
			if pin.Kind == "collection" || !marketplacePinNamed(pin, name) || cfg.MarketplacePinExcluded(entry, pin) {
				continue
			}
			if hasKind && marketplaceProtocolKind(kind) != pin.Kind {
				continue
			}
			if pin.RequiresHeld() {
				found, foundEntry, count = pin, entry, count+1
			}
		}
	}
	return found, foundEntry, count
}

func inferMarketplaceRemoveScope(source config.Source) Scope {
	if source == config.UserPersonal || source == config.Organization {
		return ScopeUser
	}
	if source == config.RepoPersonal {
		return ScopeLocal
	}
	return ScopeRepo
}

// enrichRemoveError wraps config-level disambiguation errors with an
// actionable hint that tells the user which --from/--path flags to use.
func enrichRemoveError(err error, name string, target *resolver.ResolvedArtifact) error {
	if err == nil || target == nil {
		return err
	}
	if !strings.Contains(err.Error(), "matches multiple entries") {
		return err
	}
	kindFlag := ""
	if target.Kind != ir.KindSkill {
		kindFlag = fmt.Sprintf(" --kind %s", skill.KindLabel(target.Kind))
	}
	scopeFlag := ""
	if target.Source.IsMachineScope() {
		scopeFlag = " --scope user"
	}
	hint := fmt.Sprintf(
		"use: agent-marketplace remove%s%s %q --from %q --path %q",
		kindFlag, scopeFlag, name, target.RegistryURL, target.RegistryPath,
	)
	return fmt.Errorf("%w\nto target a specific registry entry, %s", err, hint)
}
