package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"sync"

	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
)

var readIntent = config.ReadIntent

func NeedsLockBootstrap(errs []error) bool {
	for _, err := range errs {
		if config.MissingMarketplaceEvidence(err) {
			return true
		}
		var lifecycle *LockViewError
		if errors.As(err, &lifecycle) && lifecycle.Code == "lock.missing" {
			return true
		}
	}
	return false
}

func ReadLayerLock(path string, scope lockfile.Scope) (*lockfile.Document, dependencytxn.Generation, bool, error) {
	doc, generation, exists, _, err := readLayerLockWithOverlays(config.ConfigLockPaths{CanonicalLock: path, RequestedLock: path}, scope, nil)
	return doc, generation, exists, err
}

func readLayerLockWithOverlays(paths config.ConfigLockPaths, scope lockfile.Scope, overlays map[string][]byte) (*lockfile.Document, dependencytxn.Generation, bool, bool, error) {
	ev, decode, err := dependencytxn.ReadLayerLock(paths.CanonicalLock, paths.RequestedLock, scope, overlays)
	exists := ev.Digest != ""
	generation := dependencytxn.Generation{Exists: exists, Digest: ev.Digest}
	if err == nil {
		if !exists {
			return nil, dependencytxn.Generation{}, false, false, nil
		}
		return &ev.Document, generation, true, ev.Overlay, nil
	}
	if decode {
		return nil, generation, true, ev.Overlay, &LockViewError{Code: "lock.invalid", Scope: scope, Path: paths.CanonicalLock, Err: err}
	}
	if errors.Is(err, lockfile.ErrUnsafeFile) {
		err = fmt.Errorf("%w: %w", dependencytxn.ErrUnsafePath, err)
	}
	return nil, dependencytxn.Generation{}, false, false, err
}

var deployedLockOrder = []config.Source{config.Organization, config.UserPersonal, config.RepoCommitted, config.RepoPersonal}

func ReadDeployedLocks(ctx context.Context, intent config.Intent) (config.Evidence, error) {
	return readDeployedLocks(ctx, intent, nil, false)
}

// ValidateProspectivePlaceLocks binds a staged machine lock against deployed
// machine intent before that lock can be published.
func ValidateProspectivePlaceLocks(ctx context.Context, intent config.Intent, lockOverlays map[string][]byte) ([]dependencytxn.ReadAssertion, error) {
	intent.Layers[config.RepoCommitted] = config.LayerIntent{}
	intent.Layers[config.RepoPersonal] = config.LayerIntent{}
	evidence, err := readDeployedLocks(ctx, intent, lockOverlays, false)
	if err != nil {
		return nil, err
	}
	effective := config.BindDeployedPlace(intent, evidence)
	if len(effective.Errors) > 0 {
		return nil, errors.Join(effective.Errors...)
	}
	evidence.Reads = slices.DeleteFunc(slices.Clone(evidence.Reads), func(read config.ConfigRead) bool {
		return read.Overlay
	})
	return deployedPolicyReadAssertions(intent, evidence)
}

func readDeployedLocks(ctx context.Context, intent config.Intent, overlays map[string][]byte, relockOrganization bool) (config.Evidence, error) {
	evidence := config.Evidence{}
	var missing error
	docs := map[config.Source]*lockfile.Document{}
	var orgDoc *lockfile.Document
	var orgPaths config.ConfigLockPaths
	var orgRead config.ConfigRead
	for _, source := range deployedLockOrder {
		if err := ctx.Err(); err != nil {
			return evidence, err
		}
		layer := intent.Layers[source]
		if !layer.Present() || layer.Err() != nil {
			continue
		}
		if source == config.Organization {
			if err := config.ValidateOrganizationTrustUnit(layer.Path, true, true); err != nil {
				return evidence, err
			}
		}
		if !layer.NeedsLock() {
			continue
		}
		scope := lockfile.Scope(source.LockScope())
		paths, err := layerLockPaths(layer)
		if err != nil {
			return evidence, err
		}
		doc, generation, exists, overlay, err := readLayerLockWithOverlays(paths, scope, overlays)
		if err != nil {
			return evidence, err
		}
		if !exists {
			if source != config.Organization && missing == nil {
				missing = &LockViewError{Code: "lock.missing", Scope: scope, Path: paths.CanonicalLock, Err: fmt.Errorf("required %s layer lock %q is missing: %w", source, paths.CanonicalLock, os.ErrNotExist)}
			}
			continue
		}
		docs[source] = doc
		if source == config.Organization {
			orgDoc = doc
			orgPaths = paths
			orgRead = config.ConfigRead{Path: paths.CanonicalLock, RequestedPath: paths.RequestedLock, Digest: generation.Digest, Overlay: overlay}
			continue
		}
		evidence.RecordDeployedLock(source, doc, config.ConfigRead{
			Path:            paths.CanonicalLock,
			RequestedPath:   paths.RequestedLock,
			Digest:          generation.Digest,
			Overlay:         overlay,
			AcquisitionLock: true,
		})
	}
	if orgDoc != nil {
		layer := intent.Layers[config.Organization]
		if !relockOrganization {
			var expected map[string]bool
			if decls := layer.Sources(); len(FormatSourceEntries(decls)) > 0 {
				contexts, ctxErr := intentPluginLockContexts(ctx, intent, docs)
				if ctxErr != nil {
					return evidence, &LockViewError{Code: "lock.read", Scope: lockfile.ScopeOrganization, Path: orgPaths.CanonicalLock, Err: ctxErr}
				}
				expected = contexts.ExternalIdentities()
			}
			if !readOnlyGitDocumentMatches(*orgDoc, GitRegistryEntries(layer.Sources()), expected) {
				return evidence, &LockViewError{Code: "lock.stale", Scope: lockfile.ScopeOrganization, Path: orgPaths.CanonicalLock, Err: errors.New("lock does not match configuration")}
			}
		}
		evidence.RecordDeployedLock(config.Organization, orgDoc, config.ConfigRead{
			Path:            orgPaths.CanonicalLock,
			RequestedPath:   orgPaths.RequestedLock,
			Digest:          orgRead.Digest,
			Overlay:         orgRead.Overlay,
			AcquisitionLock: true,
		})
	}
	return evidence, missing
}

// intentPluginLockContexts projects the organization layer's plugin lock
// contexts from a plan over the declared sources of every layer, using the
// deployed lock snapshots as the catalog basis.
func intentPluginLockContexts(ctx context.Context, intent config.Intent, docs map[config.Source]*lockfile.Document) (*PluginLockContexts, error) {
	var registries []config.RegistryEntry
	var locked []lockfile.Document
	for _, source := range deployedLockOrder {
		layer := intent.Layers[source]
		for _, decl := range layer.Sources() {
			entry := registryEntryForDecl(decl)
			entry.Source = source
			registries = append(registries, entry)
		}
		if doc := docs[source]; doc != nil {
			locked = append(locked, *doc)
		}
	}
	cfg := &config.Config{Registries: registries}
	exact, release := DocExactSnapshots(locked, func(registry lockfile.GitRegistry, rootPath string) (string, func(), error) {
		return leaseRegistrySnapshot(ctx, registry, rootPath)
	})
	defer release()
	plan, errs, err := BuildPluginSelectionPlan(ctx, cfg, nil, "", "", exact)
	if err != nil {
		return nil, err
	}
	if hard := PluginPlanErrors(errs); len(hard) > 0 {
		return nil, errors.Join(hard...)
	}
	return BuildPluginLockContexts(plan, intent.Layers[config.Organization].Sources(), *docs[config.Organization], config.Organization)
}

// leaseRegistrySnapshot opens a registry record's committed snapshot for
// read-only use during plugin-lock planning.
func leaseRegistrySnapshot(ctx context.Context, registry lockfile.GitRegistry, rootPath string) (string, func(), error) {
	oid, err := cache.ParseGitOID(registry.Commit.String())
	if err != nil {
		return "", nil, err
	}
	path, release, err := cache.LeaseExactGitReadOnlyWithRootContext(ctx, registry.URL, oid, rootPath)
	if err != nil {
		return "", nil, err
	}
	return path, release, nil
}

func layerLockPaths(layer config.LayerIntent) (config.ConfigLockPaths, error) {
	paths, err := config.ResolveConfigLockPaths(layer.Path)
	if err == nil {
		return paths, nil
	}
	var pathErr *lockfile.Error
	invalidPath := errors.As(err, &pathErr) && pathErr.Code == lockfile.CodeInvalidPath
	if !errors.Is(err, os.ErrNotExist) && !invalidPath {
		return config.ConfigLockPaths{}, err
	}
	requested := layer.Source.LockPath(layer.Path)
	canonical, err := dependencytxn.CanonicalConfigDestination(requested)
	if err != nil {
		return config.ConfigLockPaths{}, err
	}
	return config.ConfigLockPaths{RequestedLock: requested, CanonicalLock: canonical}, nil
}

func deployedPolicyReadAssertions(intent config.Intent, evidence config.Evidence) ([]dependencytxn.ReadAssertion, error) {
	layers := append(intentLayerResults(intent), config.LayerResult{Reads: evidence.Reads})
	byRequested, err := configReadAssertions(layers, true)
	if err != nil {
		return nil, err
	}
	for _, source := range deployedLockOrder {
		layer := intent.Layers[source]
		if !layer.Present() || !layer.NeedsLock() || evidence.Locks[source] != nil {
			continue
		}
		paths, err := layerLockPaths(layer)
		if err != nil {
			return nil, err
		}
		byRequested[paths.RequestedLock] = dependencytxn.ReadAssertion{Path: paths.CanonicalLock, RequestedPath: paths.RequestedLock}
	}
	return sortedReadAssertions(byRequested), nil
}

func isMissingLockError(err error) bool {
	var lockErr *LockViewError
	return errors.As(err, &lockErr) && lockErr.Code == "lock.missing"
}

func MarketplaceAllowlistError(intent config.Intent) error {
	var entries []config.MarketplaceEntry
	for _, source := range deployedLockOrder {
		layer := intent.Layers[source]
		if !layer.Present() || layer.Err() != nil {
			continue
		}
		for _, url := range layer.MarketplaceEndpoints() {
			entries = append(entries, config.MarketplaceEntry{URL: url})
		}
	}
	return config.ValidateMarketplaceURLs(entries, intent.AllowedMarketplaces())
}

func GitRegistryEntries(decls []config.SourceDecl) []config.RegistryEntry {
	var entries []config.RegistryEntry
	for _, decl := range decls {
		if decl.Kind != config.V4SourceGit {
			continue
		}
		entries = append(entries, registryEntryForDecl(decl))
	}
	return entries
}

// FormatSourceEntries returns registry entries for every source declaration
// that opts into plugin package interpretation, git and directory alike.
func FormatSourceEntries(decls []config.SourceDecl) []config.RegistryEntry {
	var entries []config.RegistryEntry
	for _, decl := range decls {
		if decl.Format == "" {
			continue
		}
		entries = append(entries, registryEntryForDecl(decl))
	}
	return entries
}

func registryEntryForDecl(decl config.SourceDecl) config.RegistryEntry {
	return config.RegistryEntry{
		URL:             decl.URL,
		Ref:             decl.Ref,
		Path:            decl.Path,
		SourceHarness:   decl.SourceHarness,
		SourceAdapter:   decl.SourceAdapter,
		V4Kind:          decl.Kind,
		Format:          decl.Format,
		Required:        decl.Required,
		Default:         decl.All,
		V4All:           decl.All,
		V4Decisions:     append([]config.V4SelectionDecision(nil), decl.Decisions...),
		V4PlaceRequests: append([]config.V4ResourceRequest(nil), decl.PlaceRequests...),
		V4PlaceOnly:     decl.PlaceOnly,
		Collections:     config.KindSelector{Include: append([]string(nil), decl.CollectionsInclude...)},
	}
}

func intentLayerResults(intent config.Intent) []config.LayerResult {
	layers := make([]config.LayerResult, 0, len(intent.Layers))
	for _, source := range deployedLockOrder {
		layer := intent.Layers[source]
		layers = append(layers, config.LayerResult{Source: source, Path: layer.Path, Reads: layer.Reads})
	}
	return layers
}

func sortedReadAssertions(byRequested map[string]dependencytxn.ReadAssertion) []dependencytxn.ReadAssertion {
	reads := make([]dependencytxn.ReadAssertion, 0, len(byRequested))
	for _, read := range byRequested {
		reads = append(reads, read)
	}
	sort.Slice(reads, func(i, j int) bool { return reads[i].RequestedPath < reads[j].RequestedPath })
	return reads
}

func IntentReadAssertions(intent config.Intent) ([]dependencytxn.ReadAssertion, error) {
	byRequested, err := configReadAssertions(intentLayerResults(intent), false)
	if err != nil {
		return nil, err
	}
	return sortedReadAssertions(byRequested), nil
}

func transientMarketplaceReadAssertions(intent config.Intent, lockPath string) ([]dependencytxn.ReadAssertion, error) {
	organization := intent.Layers[config.Organization]
	return transientReadAssertions([]config.LayerResult{{Source: config.Organization, Path: organization.Path, Reads: organization.Reads}}, lockPath)
}

func transientAcquisitionReadAssertions(intent config.Intent, lockPath string) ([]dependencytxn.ReadAssertion, error) {
	return transientReadAssertions(intentLayerResults(intent), lockPath)
}

func transientReadAssertions(layers []config.LayerResult, lockPath string) ([]dependencytxn.ReadAssertion, error) {
	byRequested, err := configReadAssertions(layers, false)
	if err != nil {
		return nil, err
	}
	for _, layer := range layers {
		for _, read := range layer.Reads {
			if read.Overlay {
				delete(byRequested, read.RequestedPath)
			}
		}
	}
	expected, err := dependencytxn.ReadGeneration(lockPath)
	if err != nil {
		return nil, err
	}
	if expected.Exists {
		return nil, fmt.Errorf("deployed organization Marketplace lock %q must remain absent", lockPath)
	}
	byRequested[lockPath] = dependencytxn.ReadAssertion{
		Path:          lockPath,
		RequestedPath: lockPath,
		Expected:      expected,
	}
	return sortedReadAssertions(byRequested), nil
}

type transientOrganizationMarketplaceLockCacheKey struct{}

type transientOrganizationMarketplaceLockCache struct {
	mu    sync.Mutex
	path  string
	entry cachedTransientOrganizationMarketplaceLock
}

type cachedTransientOrganizationMarketplaceLock struct {
	doc    lockfile.Document
	reads  []dependencytxn.ReadAssertion
	inputs string
}

type transientOrganizationMarketplaceLockUse uint8

const (
	transientOrganizationMarketplaceLockUnused transientOrganizationMarketplaceLockUse = iota
	transientOrganizationMarketplaceLockAcquired
	transientOrganizationMarketplaceLockReused
)

func WithTransientOrganizationMarketplaceLockCache(ctx context.Context) context.Context {
	if transientOrganizationMarketplaceLockCacheFrom(ctx) != nil {
		return ctx
	}
	cache := &transientOrganizationMarketplaceLockCache{}
	return context.WithValue(ctx, transientOrganizationMarketplaceLockCacheKey{}, cache)
}

func transientOrganizationMarketplaceLockCacheFrom(ctx context.Context) *transientOrganizationMarketplaceLockCache {
	if ctx == nil {
		return nil
	}
	cache, _ := ctx.Value(transientOrganizationMarketplaceLockCacheKey{}).(*transientOrganizationMarketplaceLockCache)
	return cache
}

func cloneLockDocument(doc lockfile.Document) (lockfile.Document, error) {
	data, err := lockfile.Encode(doc)
	if err != nil {
		return lockfile.Document{}, err
	}
	return lockfile.Decode(data)
}

func (c *transientOrganizationMarketplaceLockCache) load(path string) (lockfile.Document, []dependencytxn.ReadAssertion, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.path != path {
		return lockfile.Document{}, nil, "", false
	}
	doc, err := cloneLockDocument(c.entry.doc)
	if err != nil {
		return lockfile.Document{}, nil, "", false
	}
	return doc, append([]dependencytxn.ReadAssertion(nil), c.entry.reads...), c.entry.inputs, true
}

func (c *transientOrganizationMarketplaceLockCache) store(path string, doc lockfile.Document, reads []dependencytxn.ReadAssertion, inputs string) {
	cloned, err := cloneLockDocument(doc)
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.path = path
	c.entry = cachedTransientOrganizationMarketplaceLock{
		doc:    cloned,
		reads:  append([]dependencytxn.ReadAssertion(nil), reads...),
		inputs: inputs,
	}
}

func transientOrganizationMarketplaceInputs(intent config.Intent) string {
	harnesses, _ := intent.TargetHarnesses()
	allowed := intent.AllowedRegistries()
	marketplaces := intent.AllowedMarketplaces()
	return fmt.Sprintf("harnesses=%q allowed-nil=%t allowed=%q allowed-marketplaces-nil=%t allowed-marketplaces=%q", harnesses, allowed == nil, allowed, marketplaces == nil, marketplaces)
}

func (c *transientOrganizationMarketplaceLockCache) delete(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.path == path {
		c.path = ""
		c.entry = cachedTransientOrganizationMarketplaceLock{}
	}
}

type transientOrganizationMarketplaceResolver struct {
	delegate *marketplace.Resolver
}

func (r transientOrganizationMarketplaceResolver) Resolve(ctx context.Context, cfg *config.Config, targets []hcc.Target, mode resolver.MarketplaceResolveMode) ([]resolver.ResolvedArtifact, []error) {
	return r.ResolveWithPolicy(ctx, cfg, targets, mode, nil)
}

func (r transientOrganizationMarketplaceResolver) ResolveWithPolicy(ctx context.Context, cfg *config.Config, targets []hcc.Target, mode resolver.MarketplaceResolveMode, policy resolver.MarketplaceRevocationPolicy) ([]resolver.ResolvedArtifact, []error) {
	if cfg == nil {
		return nil, nil
	}
	var artifacts []resolver.ResolvedArtifact
	var errs []error
	for _, entry := range cfg.Marketplaces {
		entryCfg := *cfg
		entryCfg.Marketplaces = []config.MarketplaceEntry{entry}
		entryMode := mode
		if entry.Source == config.Organization {
			entryMode = resolver.MarketplaceResolveModeCachedNoFetch
		}
		resolved, resolveErrs := r.delegate.ResolveWithPolicy(ctx, &entryCfg, targets, entryMode, policy)
		artifacts = append(artifacts, resolved...)
		errs = append(errs, resolveErrs...)
	}
	return artifacts, errs
}

// LookupMarketplaceRequirement forwards the optional requirement-lookup
// extension so the wrapper does not hide it from resolution.
func (r transientOrganizationMarketplaceResolver) LookupMarketplaceRequirement(ctx context.Context, q resolver.MarketplaceRequirementQuery) (resolver.MarketplaceRequirementResult, error) {
	lookup, ok := any(r.delegate).(resolver.MarketplaceRequirementLookup)
	if !ok || q.Entry.Source == config.Organization {
		return resolver.MarketplaceRequirementResult{}, nil
	}
	return lookup.LookupMarketplaceRequirement(ctx, q)
}

func effectiveConfigError(ec config.EffectiveConfig, err error) config.EffectiveConfig {
	rest := ec.Errors[min(len(ec.Organization.Errors), len(ec.Errors)):]
	ec.Organization.Errors = []error{err}
	ec.Errors = append([]error{err}, rest...)
	return ec
}

func marketplaceLockResourceCount(doc lockfile.Document) int {
	total := 0
	for _, entry := range doc.Marketplaces {
		total += len(entry.Resources)
	}
	return total
}
