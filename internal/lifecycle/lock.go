package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/sourcerevision"
)

var (
	CommitDependencyTransaction = dependencytxn.Commit
	LockSnapshotAcquiredHook    func()
)

type LockLifecycleError = pipeline.LockViewError

type RemovedMarketplaceSelectionWarning config.MarketplaceSelectionToSkip

func (s RemovedMarketplaceSelectionWarning) Error() string {
	return fmt.Sprintf(
		"marketplace resource %s/%s/%s was removed from %s; run `agent-marketplace remove %s`",
		s.Registry, s.Kind, s.Name, s.URL, s.InstalledName,
	)
}

type LockMode struct {
	Locked                                    bool
	Offline                                   bool
	Upgrade                                   bool
	Check                                     bool
	Selects                                   map[lockfile.Scope]bool
	ExplicitOrganization                      bool
	UpgradeSelection                          lockfile.UpgradeSelection
	UpgradeTargets                            *UpgradeTargetSpec
	UpgradeResult                             *UpgradeTargetResult
	IgnoreBlocked                             bool
	ReconcileUnselected                       bool
	StagedConfigEdits                         []pipeline.StagedConfigEdit
	StagedLockEdits                           []pipeline.StagedLockEdit
	CommitReads                               []dependencytxn.ReadAssertion
	CommitScope                               dependencytxn.CommitScope
	PrepareInstall                            *PreparedInstallLocks
	ReuseInstall                              *PreparedInstallLocks
	WarningSink                               *[]error
	MarketplacePolicy                         resolver.MarketplaceRevocationPolicy
	AllowOptionalRemovedMarketplaceSelections bool
	SkippedMarketplaceSelections              *[]config.MarketplaceSelectionToSkip
	SelectionGuard                            bool
	AllowTransientOrganization                bool
	// UpdatePreview, when set, receives the prepared prior/candidate view
	// before any new publication. Its error aborts preparation and nothing
	// is committed.
	UpdatePreview func(ctx context.Context, view PreparedUpdateView) error
	// PreviewNoCommit prepares candidate state without publishing: no
	// dependency transaction commit and no post-commit lock expectation
	// reindex.
	PreviewNoCommit  bool
	LockMetadataSink *[]pipeline.LockMetadata
}

// PreparedUpdateView carries the prepared prior/candidate state to the update
// preview inside lock preparation.
type PreparedUpdateView struct {
	Ws                    pipeline.Workspace
	Offline               bool
	PriorJobs             []SnapshotJob
	Overlays              map[string][]byte
	LockDesired           map[string][]byte
	DesiredSet            *ExactLockSet
	Lookup                func(*ExactLockSet, func() error) catalog.ExactSnapshotFunc
	Ec                    config.EffectiveConfig
	RefBumps              []pipeline.RefBump
	MarketplacePinsToSkip []pipeline.MarketplacePinUpdate
	DesiredJobs           []SnapshotJob
	PriorPlanner          *pluginPlanSource
}

type lockReconcileStats struct {
	retained int
	acquired int
}

func lockModeName(mode LockMode) string {
	switch {
	case mode.PrepareInstall != nil:
		return "install-prepare"
	case mode.ReuseInstall != nil:
		return "install-commit"
	case mode.Upgrade:
		return "upgrade"
	case mode.Locked:
		return "locked"
	case mode.Offline:
		return "offline"
	case mode.Check:
		return "check"
	default:
		return "sync"
	}
}

func selectedLockScopes(mode LockMode) []string {
	if mode.Selects == nil {
		return []string{"effective"}
	}
	scopes := make([]string, 0, len(mode.Selects))
	for _, scope := range []lockfile.Scope{lockfile.ScopeOrganization, lockfile.ScopeUser, lockfile.ScopeRepo, lockfile.ScopeLocal} {
		if mode.Selects[scope] {
			scopes = append(scopes, string(scope))
		}
	}
	return scopes
}

type UpgradeTargetSpec struct {
	Registry string
	Ref      string
	Path     string
	Kind     string
	Names    []string
}

type UpgradeTargetResult struct {
	Selection       lockfile.UpgradeSelection
	Notices         []string
	CheckUpgradeErr *LockLifecycleError
}

type ExactLockSet struct {
	BySource   map[string]LockedGit
	byIdentity map[string][]LockedGit
	catalogs   map[string]map[string]*catalog.Catalog
}

type SnapshotJob struct {
	Source   config.Source
	Entries  []config.RegistryEntry
	Decls    []config.SourceDecl
	Doc      lockfile.Document
	LockPath string
}

type LockedGit struct {
	Canonical string
	fetchURL  string
	ref       string
	commit    lockfile.GitOID
	snapshots map[string]string
	Unlocked  bool
}

func ParseLockSelection(value string, check bool) (map[lockfile.Scope]bool, bool, error) {
	selected := map[lockfile.Scope]bool{}
	switch value {
	case "", "all":
		selected[lockfile.ScopeUser] = true
		selected[lockfile.ScopeRepo] = true
		selected[lockfile.ScopeLocal] = true
		if check {
			selected[lockfile.ScopeOrganization] = true
		}
		return selected, false, nil
	case "organization":
		selected[lockfile.ScopeOrganization] = true
		return selected, true, nil
	default:
		scope, err := lockfile.ParseScope(value)
		if err != nil || scope == lockfile.ScopeOrganization {
			if err == nil {
				err = errors.New("organization must be selected exactly")
			}
			return nil, false, err
		}
		selected[scope] = true
		return selected, false, nil
	}
}

func resolveUpgradeTargets(ec config.EffectiveConfig, mode LockMode) (UpgradeTargetResult, error) {
	if !mode.Upgrade || mode.UpgradeTargets == nil {
		return UpgradeTargetResult{Selection: lockfile.UpgradeSelection{All: mode.Upgrade}}, nil
	}
	targets := mode.UpgradeTargets
	if targets.Registry == "" {
		return UpgradeTargetResult{Selection: lockfile.UpgradeSelection{All: true}}, nil
	}
	result := UpgradeTargetResult{}
	if targets.Registry != "" {
		canonical, err := CanonicalRegistryURL(targets.Registry)
		if err != nil {
			return result, err
		}
		type gitOccurrence struct {
			selector lockfile.GitUpgradeSelector
			root     lockfile.GitRoot
		}
		var occurrences []gitOccurrence
		for _, layer := range ec.PresentLayers() {
			scope := lockScopeForSource(layer.Source)
			if mode.Selects != nil && !mode.Selects[scope] {
				continue
			}
			current, err := loadExistingLayerDocument(layer, scope)
			if err != nil {
				return result, err
			}
			for _, entry := range pipeline.GitRegistryEntries(layer.Sources) {
				entryURL, err := CanonicalRegistryURL(entry.URL)
				if err != nil || entryURL != canonical || targets.Ref != "" && targets.Ref != entry.Ref {
					continue
				}
				rootPath := entry.Path
				if rootPath == "" {
					rootPath = "."
				}
				if targets.Path != "" && filepath.Clean(targets.Path) != rootPath {
					continue
				}
				if current == nil {
					return result, fmt.Errorf("git target %s requires an existing %s lock inventory", targets.Registry, scope)
				}
				locked, ok := findLockedGitRoot(*current, entryURL, entry.Ref, rootPath)
				if !ok {
					locked, ok = findLockedGitRootAnyRef(*current, entryURL, rootPath)
				}
				if !ok {
					return result, fmt.Errorf("git target %s@%s:%s is absent from the %s lock inventory", entryURL, entry.Ref, rootPath, scope)
				}
				occurrences = append(occurrences, gitOccurrence{selector: lockfile.GitUpgradeSelector{URL: entryURL, Ref: entry.Ref, Path: rootPath}, root: locked})
			}
		}
		if len(occurrences) == 0 {
			return result, fmt.Errorf("git target %s matched no configured registry; qualify it with --ref, --path, or --scope", targets.Registry)
		}
		if len(targets.Names) == 0 {
			for _, occurrence := range occurrences {
				selector := occurrence.selector
				selector.Path = ""
				result.Selection.Git = appendGitSelector(result.Selection.Git, selector)
			}
			if len(result.Selection.Git) > 1 {
				return result, fmt.Errorf("git target %s is ambiguous; qualify it with --ref, --path, or --scope", targets.Registry)
			}
			return result, nil
		}
		for _, name := range targets.Names {
			type gitCandidate struct {
				selector    lockfile.GitUpgradeSelector
				matchedPath string
			}
			var candidates []gitCandidate
			for _, occurrence := range occurrences {
				if !lockedRootHasResource(occurrence.root, targets.Kind, name) {
					continue
				}
				selector := occurrence.selector
				selector.Path = ""
				duplicate := false
				for _, candidate := range candidates {
					if candidate.selector == selector {
						duplicate = true
						break
					}
				}
				if !duplicate {
					candidates = append(candidates, gitCandidate{selector: selector, matchedPath: occurrence.root.Path})
				}
			}
			if len(candidates) == 0 {
				return result, fmt.Errorf("git target %s/%s does not exist in the selected locked root inventory", targets.Kind, name)
			}
			if len(candidates) > 1 {
				return result, fmt.Errorf("git target %s/%s is ambiguous; qualify it with --ref, --path, or --scope", targets.Kind, name)
			}
			candidate := candidates[0]
			result.Selection.Git = appendGitSelector(result.Selection.Git, candidate.selector)
			result.Notices = append(result.Notices, fmt.Sprintf("git target %s/%s expands to source occurrence %s@%s (all locked roots; matched path %s)", targets.Kind, name, candidate.selector.URL, candidate.selector.Ref, candidate.matchedPath))
		}
		return result, nil
	}

	return result, nil
}

func loadExistingLayerDocument(layer config.LayerResult, scope lockfile.Scope) (*lockfile.Document, error) {
	if len(pipeline.GitRegistryEntries(layer.Sources)) == 0 {
		return nil, nil
	}
	lockPath, err := lockfile.PathForConfig(layer.Path)
	if err != nil {
		name := "lock.yaml"
		if scope == lockfile.ScopeLocal {
			name = "lock.local.yaml"
		}
		lockPath = filepath.Join(filepath.Dir(layer.Path), name)
	}
	doc, _, _, err := pipeline.ReadLayerLock(lockPath, scope)
	return doc, err
}

func findLockedGitRoot(doc lockfile.Document, url, ref, rootPath string) (lockfile.GitRoot, bool) {
	for _, registry := range doc.Registries {
		if registry.URL != url || registry.Ref != ref {
			continue
		}
		for _, root := range registry.Roots {
			if root.Path == rootPath {
				return root, true
			}
		}
	}
	return lockfile.GitRoot{}, false
}

func findLockedGitRootAnyRef(doc lockfile.Document, url, rootPath string) (lockfile.GitRoot, bool) {
	var match lockfile.GitRoot
	found := 0
	for _, registry := range doc.Registries {
		if registry.URL != url {
			continue
		}
		for _, root := range registry.Roots {
			if root.Path != rootPath {
				continue
			}
			match = root
			found++
		}
	}
	return match, found == 1
}

func lockedRootHasResource(root lockfile.GitRoot, kind, name string) bool {
	for _, resource := range root.Resources {
		if resource.Kind == kind && resource.Name == name {
			return true
		}
	}
	return false
}

func appendGitSelector(selectors []lockfile.GitUpgradeSelector, incoming lockfile.GitUpgradeSelector) []lockfile.GitUpgradeSelector {
	for _, selector := range selectors {
		if selector == incoming {
			return selectors
		}
	}
	return append(selectors, incoming)
}

func DependencyStateDir() (string, error) {
	return dependencytxn.StateDir()
}

func (mode LockMode) ReadOnlyDependencies() bool {
	return mode.Check || mode.Locked || mode.Offline || mode.PrepareInstall != nil
}

func PrepareDependencyTransactions(ctx context.Context, readOnly bool) error {
	if !readOnly {
		return pipeline.RecoverDependencyTransactions(ctx)
	}
	stateDir, err := DependencyStateDir()
	if err != nil {
		return err
	}
	return dependencytxn.CheckPending(stateDir)
}

func rejectGeneratedLockSymlink(name string) (string, error) {
	return dependencytxn.ValidateDestination(filepath.Clean(name))
}

func canonicalConfigDependencyPath(name string) (string, error) {
	absolute, err := filepath.Abs(name)
	if err != nil {
		return "", fmt.Errorf("resolve config dependency path %s: %w", name, err)
	}
	return dependencytxn.CanonicalConfigDestination(filepath.Clean(absolute))
}

func CanonicalizeFuturePath(name string) (string, error) {
	missing := []string{}
	current := filepath.Clean(name)
	for {
		canonical, err := filepath.EvalSymlinks(current)
		if err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				canonical = filepath.Join(canonical, missing[i])
			}
			return canonical, nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}

func validateStagedConfigPathIdentity(edit pipeline.StagedConfigEdit) (string, error) {
	requested, err := canonicalConfigDependencyPath(edit.RequestedPath)
	if err != nil {
		// A final config symlink can be retargeted after staging. Preserve the
		// generation-conflict contract for that race; ancestor symlinks remain
		// unsafe path errors because they can redirect the transaction layer.
		if info, lstatErr := os.Lstat(filepath.Clean(edit.RequestedPath)); lstatErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: staged config path identity changed at %s", dependencytxn.ErrGenerationConflict, edit.RequestedPath)
		}
		return "", fmt.Errorf("resolve requested staged config path %s: %w", edit.RequestedPath, err)
	}
	destination, err := canonicalConfigDependencyPath(edit.Path)
	if err != nil {
		return "", fmt.Errorf("resolve staged config destination %s: %w", edit.Path, err)
	}
	if requested != destination || destination != filepath.Clean(edit.Path) {
		return "", fmt.Errorf("%w: staged config path identity changed from %s to %s", dependencytxn.ErrGenerationConflict, edit.Path, requested)
	}
	return destination, nil
}

func validateStagedLockPathIdentity(edit pipeline.StagedLockEdit) (string, error) {
	destination := filepath.Clean(edit.Path)
	if edit.Path == "" || !filepath.IsAbs(destination) {
		return "", fmt.Errorf("%w: staged lock destination %q is not an absolute path", dependencytxn.ErrGenerationConflict, edit.Path)
	}
	validated, err := dependencytxn.ValidateDestination(destination)
	if err != nil {
		return "", fmt.Errorf("validate staged lock destination %s: %w", edit.Path, err)
	}
	return validated, nil
}

func PrepareExactLocks(ctx context.Context, repoRoot, localDir string, mode LockMode) (catalog.LoadOption, int, error) {
	option, changed, _, err := PrepareRuntimeLocks(ctx, repoRoot, localDir, mode)
	return option, changed, err
}

func ReconcileCommandDependencies(ctx context.Context, repoRoot, localDir string, ignoreBlocked bool, edits []pipeline.StagedConfigEdit) (pipeline.DependencyLockView, error) {
	var warnings []error
	var lockMetadata []pipeline.LockMetadata
	option, _, lease, err := PrepareRuntimeLocks(ctx, repoRoot, localDir, LockMode{IgnoreBlocked: ignoreBlocked, StagedConfigEdits: edits, WarningSink: &warnings, LockMetadataSink: &lockMetadata})
	if err != nil {
		return pipeline.DependencyLockView{}, err
	}
	return pipeline.DependencyLockView{CatalogOption: option, ExactLockLease: lease, LockMetadata: lockMetadata, Warnings: warnings}, nil
}

func ReconcileCleanupDependencies(ctx context.Context, root string, edits []pipeline.StagedConfigEdit, reads []dependencytxn.ReadAssertion, scope dependencytxn.CommitScope) error {
	_, _, _, err := PrepareRuntimeLocks(ctx, root, "", LockMode{Offline: true, IgnoreBlocked: true, StagedConfigEdits: edits, CommitReads: reads, CommitScope: scope})
	return err
}

type configTransactionSnapshot struct {
	path         string
	generation   dependencytxn.Generation
	expectedMode os.FileMode
	bytes        []byte
	mode         os.FileMode
	reads        []config.ConfigRead
}

func SnapshotEffectiveConfigs(ec config.EffectiveConfig, overlays map[string][]byte) (map[config.Source]configTransactionSnapshot, error) {
	snapshots := make(map[config.Source]configTransactionSnapshot)
	writablePaths := make(map[string]config.Source)
	for _, layer := range ec.PresentLayers() {
		participantPath, err := canonicalConfigDependencyPath(layer.Path)
		if err != nil {
			return nil, fmt.Errorf("resolve configuration transaction participant %s: %w", layer.Path, err)
		}
		if layer.Source.IsWritable() {
			if other, duplicate := writablePaths[participantPath]; duplicate {
				return nil, fmt.Errorf("%w: writable config layers %s and %s share destination %s", dependencytxn.ErrGenerationConflict, other, layer.Source, participantPath)
			}
			writablePaths[participantPath] = layer.Source
		}
		raw, generation, expectedMode, err := dependencytxn.ReadSnapshot(participantPath)
		if err != nil {
			return nil, err
		}
		mode := os.FileMode(0o644)
		if generation.Exists {
			mode = expectedMode
		} else if _, staged := overlays[participantPath]; !staged {
			return nil, fmt.Errorf("configuration layer disappeared while loading: %s", layer.Path)
		}
		snapshots[layer.Source] = configTransactionSnapshot{path: participantPath, generation: generation, expectedMode: expectedMode, bytes: raw, mode: mode, reads: layer.Reads}
	}
	reads, err := effectiveReadAssertions(ec, nil, nil)
	if err != nil {
		return nil, err
	}
	if err := dependencytxn.ValidateReadAssertions(reads); err != nil {
		return nil, err
	}
	return snapshots, nil
}

func effectiveReadAssertions(ec config.EffectiveConfig, staged map[string]pipeline.StagedConfigEdit, stagedLocks map[string]pipeline.StagedLockEdit) ([]dependencytxn.ReadAssertion, error) {
	byAlias := make(map[string]dependencytxn.ReadAssertion)
	byPath := make(map[string]config.ConfigRead)
	for _, layer := range ec.PresentLayers() {
		for _, read := range layer.Reads {
			if previous, exists := byPath[read.Path]; exists {
				if dependencytxn.ClassifyDestination(previous.RequestedPath) != dependencytxn.AuthorityLegacy && dependencytxn.ClassifyDestination(read.RequestedPath) != dependencytxn.AuthorityLegacy {
					priorPath, priorErr := canonicalConfigDependencyPath(previous.RequestedPath)
					readPath, readErr := canonicalConfigDependencyPath(read.RequestedPath)
					if priorErr != nil || readErr != nil {
						return nil, errors.Join(priorErr, readErr)
					}
					if priorPath != readPath {
						return nil, fmt.Errorf("%w: layer destinations %s and %s resolve to the same object", dependencytxn.ErrUnsafePath, priorPath, readPath)
					}
				}
				if previous.Digest != read.Digest {
					return nil, fmt.Errorf("%w: inconsistent config read at %s", dependencytxn.ErrGenerationConflict, read.Path)
				}
			}
			byPath[read.Path] = read
			expected := dependencytxn.Generation{Exists: true, Digest: read.Digest}
			if read.Overlay {
				if staged == nil && stagedLocks == nil {
					continue
				}
				path := read.Path
				if _, exists := staged[path]; !exists {
					if canonical, err := canonicalConfigDependencyPath(read.RequestedPath); err == nil {
						path = canonical
					}
				}
				if edit, exists := staged[path]; exists && dependencytxn.Digest(edit.Bytes) == read.Digest {
					expected = edit.Expected
				} else if lockEdit, exists := stagedLocks[path]; exists && dependencytxn.Digest(lockEdit.Bytes) == read.Digest {
					expected = lockEdit.Expected
				} else {
					return nil, fmt.Errorf("%w: unmatched config overlay at %s", dependencytxn.ErrGenerationConflict, read.Path)
				}
			}
			assertion := dependencytxn.ReadAssertion{Path: read.Path, RequestedPath: read.RequestedPath, Expected: expected}
			if previous, exists := byAlias[read.RequestedPath]; exists && previous != assertion {
				return nil, fmt.Errorf("%w: config alias changed at %s", dependencytxn.ErrGenerationConflict, read.RequestedPath)
			}
			byAlias[read.RequestedPath] = assertion
		}
	}
	reads := make([]dependencytxn.ReadAssertion, 0, len(byAlias))
	for _, read := range byAlias {
		reads = append(reads, read)
	}
	sort.Slice(reads, func(i, j int) bool { return reads[i].RequestedPath < reads[j].RequestedPath })
	return reads, nil
}

func SameConfigSnapshots(left, right map[config.Source]configTransactionSnapshot) bool {
	if len(left) != len(right) {
		return false
	}
	for source, a := range left {
		b, ok := right[source]
		if !ok || a.path != b.path || a.generation != b.generation || !slices.Equal(a.reads, b.reads) {
			return false
		}
	}
	return true
}

func LoadStableEffectiveWith(ctx context.Context, options config.LoadEffectiveOptions, load func(context.Context, config.LoadEffectiveOptions) config.EffectiveConfig) (config.EffectiveConfig, map[config.Source]configTransactionSnapshot, error) {
	probe := load(ctx, options)
	before, err := SnapshotEffectiveConfigs(probe, options.FileOverlays)
	if err != nil {
		return probe, nil, err
	}
	fresh := load(ctx, options)
	after, err := SnapshotEffectiveConfigs(fresh, options.FileOverlays)
	if err != nil {
		return fresh, nil, err
	}
	if !SameConfigSnapshots(before, after) {
		return fresh, nil, fmt.Errorf("%w: configuration changed while loading", dependencytxn.ErrGenerationConflict)
	}
	return fresh, after, nil
}

type ExactLockLeaseFunc func(context.Context) (func(), error)

func PrepareRuntimeLocks(ctx context.Context, repoRoot, localDir string, mode LockMode) (resultOption catalog.LoadOption, changed int, resultLease ExactLockLeaseFunc, resultErr error) {
	started := time.Now()
	modeName := lockModeName(mode)
	scopes := selectedLockScopes(mode)
	slog.Info("lock lifecycle started", "mode", modeName, "scopes", scopes, "offline", mode.Offline, "check", mode.Check)
	defer func() {
		attrs := []any{"mode", modeName, "scopes", scopes, "duration_ms", time.Since(started).Milliseconds(), "changed", changed}
		if resultErr != nil {
			attrs = append(attrs, "error", resultErr)
			slog.Error("lock lifecycle failed", attrs...)
			return
		}
		slog.Info("lock lifecycle completed", attrs...)
	}()
	ctx, closeRevisionSession := sourcerevision.WithSession(ctx)
	defer func() {
		if closeErr := closeRevisionSession(); closeErr != nil {
			resultErr = errors.Join(resultErr, closeErr)
		}
	}()

	ws, err := pipeline.WorkspaceForRoots(repoRoot, localDir)
	if err != nil {
		return nil, 0, nil, err
	}
	stateDir, err := DependencyStateDir()
	if err != nil {
		return nil, 0, nil, err
	}
	if err := dependencytxn.ValidateReadAssertions(mode.CommitReads); err != nil {
		return nil, 0, nil, err
	}
	if err := PrepareDependencyTransactions(ctx, mode.ReadOnlyDependencies()); err != nil {
		return nil, 0, nil, err
	}
	overlays := make(map[string][]byte, len(mode.StagedConfigEdits)+len(mode.StagedLockEdits))
	stagedEdits := make(map[string]pipeline.StagedConfigEdit, len(mode.StagedConfigEdits))
	for _, edit := range mode.StagedConfigEdits {
		destination, err := validateStagedConfigPathIdentity(edit)
		if err != nil {
			return nil, 0, nil, err
		}
		if _, duplicate := stagedEdits[destination]; duplicate {
			return nil, 0, nil, fmt.Errorf("%w: duplicate staged config destination %s", dependencytxn.ErrGenerationConflict, destination)
		}
		edit.Path = destination
		stagedEdits[destination] = edit
		overlays[destination] = edit.Bytes
	}
	stagedLocks := make(map[string]pipeline.StagedLockEdit, len(mode.StagedLockEdits))
	for _, edit := range mode.StagedLockEdits {
		destination, err := validateStagedLockPathIdentity(edit)
		if err != nil {
			return nil, 0, nil, err
		}
		if _, duplicate := stagedLocks[destination]; duplicate {
			return nil, 0, nil, fmt.Errorf("%w: duplicate staged lock destination %s", dependencytxn.ErrGenerationConflict, destination)
		}
		if _, collision := stagedEdits[destination]; collision {
			return nil, 0, nil, fmt.Errorf("%w: staged lock destination %s collides with a staged config edit", dependencytxn.ErrGenerationConflict, destination)
		}
		edit.Path = destination
		stagedLocks[destination] = edit
		overlays[destination] = edit.Bytes
	}
	loadOptions := config.LoadEffectiveOptions{
		RepoRoot: ws.RepoRoot(), LocalConfigDir: ws.LocalConfigDir(),
		FileOverlays:       overlays,
		RelockOrganization: mode.ExplicitOrganization && !mode.Check && !mode.Locked && !mode.Offline,
	}
	loadMode := pipeline.ConfigLoadStrict
	if mode.AllowTransientOrganization && !mode.Offline {
		loadMode = pipeline.ConfigLoadOnline
	} else if !mode.Check && mode.ReuseInstall != nil {
		loadMode = pipeline.ConfigLoadCached
	} else if !mode.Check && !mode.Offline && !mode.Locked {
		loadMode = pipeline.ConfigLoadOnline
	}
	loadEffective := func(ctx context.Context, opts config.LoadEffectiveOptions) config.EffectiveConfig {
		return pipeline.LoadEffective(ctx, loadMode, opts, mode.MarketplacePolicy)
	}
	ec, configSnapshots, err := LoadStableEffectiveWith(ctx, loadOptions, loadEffective)
	if err != nil {
		return nil, 0, nil, err
	}
	canBootstrapMarketplace := !mode.ReadOnlyDependencies() && mode.PrepareInstall == nil && mode.ReuseInstall == nil && len(mode.StagedConfigEdits) == 0 && len(mode.StagedLockEdits) == 0 && mode.CommitScope == nil
	missingMarketplaceEvidence := pipeline.NeedsLockBootstrap(ec.Errors)
	// Resource-free registrations bind without lock evidence, so they never
	// surface as missing-evidence errors. Only a clean read may acquire for
	// them: invalid config, policy denial, and lock errors refuse first.
	unacquiredRegistration := false
	if len(ec.Errors) == 0 {
		unacquiredRegistration = len(unrecordedWritableMarketplaceRegistrations(ec, mode.Selects)) > 0
	}
	if canBootstrapMarketplace && (missingMarketplaceEvidence || unacquiredRegistration) {
		slog.Debug("marketplace lock bootstrap triggered", "missing_evidence", missingMarketplaceEvidence, "unacquired_registration", unacquiredRegistration)
		bootstrapChanged, skipped, err := bootstrapMissingMarketplaceLocks(ctx, ws.RepoRoot(), ws.LocalConfigDir(), mode.Selects, mode.MarketplacePolicy, mode.AllowOptionalRemovedMarketplaceSelections)
		if err != nil {
			return nil, 0, nil, err
		}
		if len(skipped) > 0 {
			loadOptions.SkipMarketplaceSelections = append(loadOptions.SkipMarketplaceSelections, skipped...)
			if mode.SkippedMarketplaceSelections != nil {
				*mode.SkippedMarketplaceSelections = append(*mode.SkippedMarketplaceSelections, skipped...)
			}
			if mode.WarningSink != nil {
				for _, selection := range skipped {
					*mode.WarningSink = append(*mode.WarningSink, RemovedMarketplaceSelectionWarning(selection))
				}
			}
		}
		changed += bootstrapChanged
		if missingMarketplaceEvidence || bootstrapChanged > 0 {
			ec, configSnapshots, err = LoadStableEffectiveWith(ctx, loadOptions, loadEffective)
			if err != nil {
				return nil, 0, nil, err
			}
		}
	}
	consumed := make(map[string]int, len(stagedEdits))
	consumedLocks := make(map[string]int, len(stagedLocks))
	for source, snapshot := range configSnapshots {
		if !source.IsWritable() {
			continue
		}
		edit, ok := stagedEdits[snapshot.path]
		if !ok {
			continue
		}
		consumed[snapshot.path]++
		// The snapshot was loaded from the staged overlay, so its digest describes
		// the desired bytes rather than the destination generation. Preserve the
		// generation captured before staging; the dependency transaction validates
		// it against the destination immediately before publication.
		snapshot.generation = edit.Expected
		if edit.Mode != 0 {
			snapshot.mode = edit.Mode
		}
		configSnapshots[source] = snapshot
	}
	for path := range stagedEdits {
		if consumed[path] != 1 {
			return nil, 0, nil, fmt.Errorf("%w: staged config %s matched %d effective writable layers", dependencytxn.ErrGenerationConflict, path, consumed[path])
		}
	}
	if mode.ReuseInstall != nil || mode.Check && !mode.Locked {
		ec.Errors = slices.DeleteFunc(ec.Errors, func(err error) bool {
			var lockErr *pipeline.LockViewError
			if !errors.As(err, &lockErr) || lockErr.Code != "lock.missing" {
				return false
			}
			if mode.ReuseInstall != nil {
				for _, path := range mode.ReuseInstall.LockPaths {
					if lockErr.Path == path {
						return true
					}
				}
			}
			if mode.Check && !mode.Locked {
				for _, layer := range ec.PresentLayers() {
					if lockScopeForSource(layer.Source) == lockErr.Scope {
						return true
					}
				}
			}
			return false
		})
	}
	// A resource-free registration without an identity record is what lock
	// would write. Check and locked modes refuse it here, before resolution
	// could trust the endpoint's identity on first use. Only a clean read
	// decides: missing locks, binding mismatches, and policy denials keep
	// their own refusals below.
	if (mode.Check || mode.Locked) && len(ec.Errors) == 0 {
		changed, err := unrecordedRegistrationRefusals(ec, configSnapshots, mode)
		if err != nil {
			return nil, changed, nil, err
		}
	}
	if mode.Check && pipeline.NeedsLockBootstrap(ec.Errors) {
		changeErr := &LockLifecycleError{Code: "lock.change-required", Err: errors.Join(ec.Errors...)}
		for _, loadErr := range ec.Errors {
			var lockErr *pipeline.LockViewError
			if errors.As(loadErr, &lockErr) && lockErr.Code == "lock.missing" {
				changeErr.Scope = lockErr.Scope
				changeErr.Path = lockErr.Path
				break
			}
		}
		return nil, 1, nil, changeErr
	}
	if len(ec.Errors) > 0 && (!mode.IgnoreBlocked || !config.OnlyRegistryURLBlockedErrors(ec.Errors)) {
		return nil, 0, nil, errors.Join(ec.Errors...)
	}
	if mode.IgnoreBlocked && config.OnlyRegistryURLBlockedErrors(ec.Errors) {
		mode.Offline = true
		slog.Debug("blocked-registry removal reuses existing exact snapshots only")
	}
	if mode.PrepareInstall != nil {
		mode.PrepareInstall.reads, err = installPreparationReads(ec, stagedEdits, mode.PrepareInstall)
		if err != nil {
			return nil, 0, nil, err
		}
	}
	resolvedTargets, err := resolveUpgradeTargets(ec, mode)
	if err != nil {
		return nil, 0, nil, err
	}
	mode.UpgradeSelection = resolvedTargets.Selection
	if mode.UpgradeResult != nil {
		*mode.UpgradeResult = resolvedTargets
	}

	set := ExactLockSet{BySource: map[string]LockedGit{}, byIdentity: map[string][]LockedGit{}}
	lockExpectations := map[string]dependencytxn.Generation{}
	lockModes := map[string]os.FileMode{}
	LockDesired := map[string][]byte{}
	var snapshots []SnapshotJob
	var priorSnapshots []SnapshotJob
	var desiredFiles []dependencytxn.DesiredFile
	configDesired := make(map[config.Source][]byte)
	for source, snapshot := range configSnapshots {
		if edit, ok := stagedEdits[snapshot.path]; ok {
			configDesired[source] = edit.Bytes
		}
	}
	organizationRequiresLock := false
	var checkUpgradeErr *LockLifecycleError
	checkHasDrift := false
	// Exact snapshot acquisition, verification, and dependency publication form
	// one GC-critical section. Preserve the lock order: namespace before
	// dependency transaction destinations.
	var releaseSnapshotLease func()
	var fallbackReleases []func()
	var exactSnapshotMu sync.Mutex
	snapshotLeaseAttempted := false
	ensureSnapshotLease := func() error {
		if snapshotLeaseAttempted {
			return nil
		}
		snapshotLeaseAttempted = true
		var err error
		if mode.Check || mode.Offline {
			releaseSnapshotLease, err = cache.AcquireExactGitNamespaceReadOnlyLeaseWithContext(ctx)
		} else {
			releaseSnapshotLease, err = cache.AcquireExactGitNamespaceLeaseWithContext(ctx)
		}
		if err != nil {
			// A cold read-only check must not create coordination state. Let
			// addLayerSnapshots return its established snapshot-unavailable
			// diagnostic when there is no namespace to protect.
			if (mode.Check || mode.Offline) && errors.Is(err, cache.ErrExactGitCoordinationUnavailable) {
				return nil
			}
			return fmt.Errorf("acquire exact cache snapshot publication lease: %w", err)
		}
		ctx = cache.ContextWithExactGitNamespaceLease(ctx)
		return nil
	}
	defer func() {
		if releaseSnapshotLease != nil {
			releaseSnapshotLease()
		}
	}()
	// The plugin selection plan is built once over the merged configuration
	// after every layer's acquisition, so plugin-v1 manifests commit exactly
	// the selection the resolver performs.
	pluginSnapshots := map[string]acquiredSnap{}
	pluginFetchURLs := map[string]string{}
	var pluginEntries []config.RegistryEntry
	for _, layer := range ec.PresentLayers() {
		for _, entry := range pipeline.GitRegistryEntries(layer.Sources) {
			canonical, err := CanonicalRegistryURL(entry.URL)
			if err != nil {
				return nil, changed, nil, err
			}
			pluginFetchURLs[gitLockIdentity(canonical, entry.Ref)] = entry.URL
			pluginEntries = append(pluginEntries, entry)
		}
	}
	pluginFetchURL, fetchURLErr := newFetchURLResolver(pluginEntries)
	if fetchURLErr != nil {
		return nil, changed, nil, fetchURLErr
	}
	var deferredPluginWrites []deferredLayerWrite
	planner := &pluginPlanSource{
		merged:    ec.Merged,
		localCfg:  ec.Local,
		repoRoot:  ws.RepoRoot(),
		localDir:  ws.LocalConfigDir(),
		offline:   mode.Offline,
		readOnly:  mode.ReadOnlyDependencies(),
		snapshots: pluginSnapshots,
		fetchURLs: pluginFetchURLs,
		fetchURL:  pluginFetchURL,
		docs: func() []lockfile.Document {
			var out []lockfile.Document
			for _, l := range ec.PresentLayers() {
				if len(pipeline.GitRegistryEntries(l.Sources)) == 0 {
					continue
				}
				path, err := layerLockDestination(l, configSnapshots)
				if err != nil {
					continue
				}
				if doc, _, exists, err := pipeline.ReadLayerLock(path, lockScopeForSource(l.Source)); err == nil && exists {
					out = append(out, *doc)
				}
			}
			for _, dw := range deferredPluginWrites {
				out = append(out, dw.job.doc)
			}
			return out
		},
	}
	// The update selection guard and preview re-verify the previously
	// published locks, whose plugin-v1 roots need a plan resolved against
	// those prior documents rather than the candidate acquisitions.
	priorPlanner := &pluginPlanSource{
		merged:    ec.Merged,
		localCfg:  ec.Local,
		repoRoot:  ws.RepoRoot(),
		localDir:  ws.LocalConfigDir(),
		offline:   mode.Offline,
		readOnly:  mode.ReadOnlyDependencies(),
		snapshots: map[string]acquiredSnap{},
		fetchURLs: pluginFetchURLs,
		fetchURL:  pluginFetchURL,
		docs: func() []lockfile.Document {
			out := make([]lockfile.Document, 0, len(priorSnapshots))
			for _, job := range priorSnapshots {
				out = append(out, job.Doc)
			}
			return out
		},
	}
	emitLayer := func(dw deferredLayerWrite) error {
		gitFresh := dw.gitFresh
		if dw.exists && dw.current != nil && dw.current.APIVersion == lockfile.APIVersionV1 && writableV1RequiresUpgrade(dw.scope, mode) {
			gitFresh = false
		}
		doc := dw.doc
		if mode.PrepareInstall != nil {
			mode.PrepareInstall.Documents[dw.lockPath] = doc
		}
		fresh := dw.exists && gitFresh && !dw.hasStagedLock
		if !fresh {
			if mode.Locked && !dw.implicitOrg || dw.implicitOrg && dw.exists || !dw.selected && !mode.Upgrade {
				return &LockLifecycleError{Code: "lock.stale", Scope: dw.scope, Path: dw.lockPath, Err: errors.New("lock does not match configuration")}
			}
			if !dw.implicitOrg {
				changed++
				data, err := lockfile.Encode(doc)
				if err != nil {
					return err
				}
				LockDesired[dw.lockPath] = data
				fileMode := lockModes[dw.lockPath]
				if !dw.generation.Exists {
					fileMode = 0o644
				}
				desiredFiles = append(desiredFiles, dependencytxn.DesiredFile{Path: dw.lockPath, Expected: dw.generation, ExpectedMode: lockModes[dw.lockPath], Bytes: data, Mode: fileMode})
			}
		}
		layerChangedCount := 0
		if !fresh {
			layerChangedCount = 1
		}
		slog.Debug("lock layer reconciled", "scope", dw.scope, "operation", dw.operation, "retained", dw.stats.retained, "acquired", dw.stats.acquired, "changed", layerChangedCount)
		snapshots = append(snapshots, SnapshotJob{Source: dw.layer.Source, Entries: dw.remote, Decls: dw.layer.Sources, Doc: doc})
		return nil
	}
	for _, layer := range ec.PresentLayers() {
		scope := lockScopeForSource(layer.Source)
		remote := pipeline.GitRegistryEntries(layer.Sources)
		if scope == lockfile.ScopeOrganization && len(remote) > 0 {
			organizationRequiresLock = true
		}
		lockPath, pathErr := layerLockDestination(layer, configSnapshots)
		if pathErr != nil {
			return nil, changed, nil, pathErr
		}
		selected := mode.Selects == nil || mode.Selects[scope]
		current, generation, exists, loadErr := pipeline.ReadLayerLock(lockPath, scope)
		if loadErr != nil {
			if mode.Upgrade && !selected {
				continue
			}
			return nil, changed, nil, loadErr
		}
		stagedLock, hasStagedLock := stagedLocks[lockPath]
		if hasStagedLock && !layer.Source.IsWritable() {
			hasStagedLock = false
		}
		if exists && current != nil {
			priorSnapshots = append(priorSnapshots, SnapshotJob{Source: layer.Source, Entries: remote, Decls: layer.Sources, Doc: *current, LockPath: lockPath})
		}
		if len(remote) > 0 || exists || hasStagedLock {
			lockExpectations[lockPath] = generation
			_, currentMode, stateErr := dependencytxn.ReadGenerationAndMode(lockPath)
			if stateErr != nil {
				return nil, changed, nil, stateErr
			}
			lockModes[lockPath] = currentMode
		}
		if len(remote) == 0 && !exists && !hasStagedLock && !directorySelectsExternalPlugin(ctx, planner, layer.Sources, layer.Source) {
			continue
		}
		implicitOrg := scope == lockfile.ScopeOrganization && !mode.ExplicitOrganization
		if implicitOrg && !exists && mode.PrepareInstall == nil {
			for _, entry := range remote {
				canonical, err := CanonicalRegistryURL(entry.URL)
				if err != nil {
					return nil, changed, nil, err
				}
				set.BySource[sourceLockKey(layer.Source, canonical, entry.Ref)] = LockedGit{Unlocked: true}
			}
			slog.Debug("organization registry layer remains Unlocked", "registries", len(remote))
			continue
		}
		if !selected && !mode.Upgrade {
			continue
		}
		if mode.Upgrade && !selected && !mode.ReconcileUnselected {
			if !exists || current == nil || !unselectedLayerIsFresh(ctx, planner, remote, layer.Sources, *current, layer.Source) {
				continue
			}
			if err := ensureSnapshotLease(); err != nil {
				return nil, changed, nil, err
			}
			snapshots = append(snapshots, SnapshotJob{Source: layer.Source, Entries: remote, Decls: layer.Sources, Doc: *current})
			continue
		}
		if !exists && mode.Locked && !implicitOrg {
			return nil, changed, nil, &LockLifecycleError{Code: "lock.missing", Scope: scope, Path: lockPath, Err: os.ErrNotExist}
		}
		if mode.Check {
			fresh := exists && current != nil && unselectedLayerIsFresh(ctx, planner, remote, layer.Sources, *current, layer.Source)
			if fresh && current.APIVersion == lockfile.APIVersionV1 && !implicitOrg && !mode.Locked {
				if checkUpgradeErr == nil {
					checkUpgradeErr = &LockLifecycleError{Code: "lock.version-upgrade-required", Scope: scope, Path: lockPath, Err: errors.New("lock schema upgrade to v2 required")}
				}
				fresh = false
			} else if !fresh {
				checkHasDrift = true
			}
			if !fresh {
				if mode.Locked {
					return nil, changed, nil, &LockLifecycleError{Code: "lock.stale", Scope: scope, Path: lockPath, Err: errors.New("lock does not match configuration")}
				}
				changed++
				continue
			}
			if err := ensureSnapshotLease(); err != nil {
				return nil, changed, nil, err
			}
			snapshots = append(snapshots, SnapshotJob{Source: layer.Source, Entries: remote, Decls: layer.Sources, Doc: *current})
			continue
		}

		if hasStagedLock {
			consumedLocks[lockPath]++
			stagedDoc, decodeErr := lockfile.Decode(stagedLock.Bytes)
			if decodeErr == nil {
				decodeErr = lockfile.ValidateScope(stagedDoc, scope)
			}
			if decodeErr != nil {
				return nil, changed, nil, &LockLifecycleError{Code: "lock.invalid", Scope: scope, Path: lockPath, Err: decodeErr}
			}
			current = &stagedDoc
		}
		operation := lockfile.OperationSync
		if mode.Upgrade && selected && !implicitOrg {
			operation = lockfile.OperationUpgrade
		}
		var gitDesired reconciledDocument
		var gitFresh bool
		var deferred *pluginDeferred
		if mode.ReuseInstall != nil {
			gitDesired, gitFresh = reuseInstallDocument(ctx, mode.ReuseInstall, lockPath, scope, remote, layer.Sources, current, planner, layer.Source)
		} else {
			gitDesired, gitFresh, deferred = reconcileLayerDocument(ctx, scope, remote, layer.Sources, current, operation, mode.UpgradeSelection, mode.Offline, mode.ReadOnlyDependencies(), allowedRegistries(ec), ensureSnapshotLease)
		}
		if gitDesired.err != nil {
			return nil, changed, nil, gitDesired.err
		}
		for _, result := range gitDesired.acquired {
			for rootPath, snapshot := range result.Snapshots {
				pluginSnapshots[gitLockRootIdentity(result.Registry.URL, result.Registry.Ref, rootPath)] = acquiredSnap{path: snapshot, commit: result.OID.String()}
			}
		}
		doc := gitDesired.doc
		if mode.PrepareInstall != nil {
			mode.PrepareInstall.Documents[lockPath] = doc
			if mode.PrepareInstall.targetLockPaths[lockPath] {
				for _, registry := range doc.Registries {
					identity := gitLockIdentity(registry.URL, registry.Ref)
					mode.PrepareInstall.commits[identity] = registry.Commit.Hex()
					mode.PrepareInstall.locked[identity] = lockedCommitIs(current, identity, registry.Commit.Hex())
				}
			}
		}
		if len(gitDesired.acquired) > 0 {
			planner.built = false
		}
		if deferred != nil {
			planner.built = false
			deferredPluginWrites = append(deferredPluginWrites, deferredLayerWrite{
				layer: layer, scope: scope, lockPath: lockPath, remote: remote,
				stats: gitDesired.stats, current: current, generation: generation,
				exists: exists, implicitOrg: implicitOrg, selected: selected,
				hasStagedLock: hasStagedLock, operation: operation, job: deferred,
			})
			continue
		}
		if err := emitLayer(deferredLayerWrite{
			layer: layer, scope: scope, lockPath: lockPath, remote: remote,
			doc: gitDesired.doc, stats: gitDesired.stats, gitFresh: gitFresh,
			current: current, generation: generation, exists: exists,
			implicitOrg: implicitOrg, selected: selected, hasStagedLock: hasStagedLock,
			operation: operation,
		}); err != nil {
			return nil, changed, nil, err
		}
	}
	if len(deferredPluginWrites) > 0 {
		plan, planErrs, planErr := planner.get(ctx)
		if planErr != nil {
			return nil, changed, nil, planErr
		}
		if hard := pipeline.PluginPlanErrors(planErrs); len(hard) > 0 {
			return nil, changed, nil, errors.Join(hard...)
		}
		for i := range deferredPluginWrites {
			dw := &deferredPluginWrites[i]
			doc, gitFresh, err := dw.job.finish(ctx, plan, dw.layer.Source)
			if err != nil {
				return nil, changed, nil, err
			}
			dw.doc = doc
			dw.gitFresh = gitFresh
			if err := emitLayer(*dw); err != nil {
				return nil, changed, nil, err
			}
		}
	}
	for path := range stagedLocks {
		if consumedLocks[path] != 1 {
			return nil, changed, nil, fmt.Errorf("%w: staged lock %s matched %d effective writable layers", dependencytxn.ErrGenerationConflict, path, consumedLocks[path])
		}
	}
	for _, job := range snapshots {
		if len(job.Doc.Registries) > 0 {
			if err := ensureSnapshotLease(); err != nil {
				return nil, changed, nil, err
			}
		}
		if err := addLayerSnapshots(ctx, &set, job.Source, job.Entries, job.Decls, job.Doc, mode.Offline, mode.Check, mode.WarningSink, planner); err != nil {
			return nil, changed, nil, err
		}
	}
	exactSnapshot := func(target *ExactLockSet, validate func() error) catalog.ExactSnapshotFunc {
		return func(entry config.RegistryEntry) (string, string, error) {
			if validate != nil {
				if err := validate(); err != nil {
					return "", "", err
				}
			}
			canonical, err := CanonicalRegistryURL(entry.URL)
			if err != nil {
				return "", "", err
			}
			key := sourceLockKey(entry.Source, canonical, entry.Ref)
			locked, ok := target.BySource[key]
			if !ok {
				candidates := target.byIdentity[gitLockIdentity(canonical, entry.Ref)]
				if len(candidates) != 1 {
					return "", "", &LockLifecycleError{Code: "lock.lookup", Err: fmt.Errorf("no unambiguous lock for %s@%s", canonical, entry.Ref)}
				}
				locked = candidates[0]
			}
			if locked.Unlocked {
				return "", "", nil
			}
			rootPath, err := cache.NormalizeExactGitRoot(entry.Path)
			if err != nil {
				return "", "", err
			}
			exactSnapshotMu.Lock()
			defer exactSnapshotMu.Unlock()
			snapshot, found := locked.snapshots[rootPath]
			if !found {
				if mode.Check || mode.Offline {
					var release func()
					snapshot, release, err = cache.LeaseExactGitReadOnlyWithRootContext(ctx, canonical, locked.commit, rootPath)
					if err != nil {
						return "", "", err
					}
					if release != nil {
						fallbackReleases = append(fallbackReleases, release)
					}
				} else {
					snapshot, err = cache.AcquireExactGitWithRootContext(ctx, canonical, locked.fetchURL, locked.commit, rootPath)
					if err != nil {
						return "", "", err
					}
				}
				locked.snapshots[rootPath] = snapshot
			}
			catalogKey := canonical + "@" + locked.commit.String() + ":" + entry.Path
			return snapshot, catalogKey, nil
		}
	}
	if mode.Upgrade && mode.SelectionGuard && len(LockDesired) > 0 {
		if err := ensureSnapshotLease(); err != nil {
			return nil, changed, nil, err
		}
		if err := guardNewlyMissingSelections(ctx, ws, mode.Offline, priorSnapshots, snapshots, priorPlanner, overlays, LockDesired, &set, exactSnapshot); err != nil {
			return nil, changed, nil, err
		}
	}
	// Requested preview comparisons complete before any new publication: the
	// callback resolves the prepared prior/candidate state and its error
	// aborts preparation with nothing committed.
	if mode.UpdatePreview != nil {
		if err := mode.UpdatePreview(ctx, PreparedUpdateView{
			Ws:           ws,
			Offline:      mode.Offline,
			PriorJobs:    priorSnapshots,
			DesiredJobs:  snapshots,
			PriorPlanner: priorPlanner,
			Overlays:     overlays,
			LockDesired:  LockDesired,
			DesiredSet:   &set,
			Lookup:       exactSnapshot,
			Ec:           ec,
		}); err != nil {
			return nil, changed, nil, err
		}
	}
	if mode.LockMetadataSink != nil {
		*mode.LockMetadataSink = snapshotLockMetadata(snapshots)
	}
	if !mode.Check && !mode.PreviewNoCommit {
		for _, layer := range ec.PresentLayers() {
			snapshot, ok := configSnapshots[layer.Source]
			if !ok {
				continue
			}
			if data, staged := configDesired[layer.Source]; staged {
				desiredFiles = append(desiredFiles, dependencytxn.DesiredFile{Path: snapshot.path, Expected: snapshot.generation, ExpectedMode: snapshot.expectedMode, Bytes: data, Mode: snapshot.mode})
				delete(configSnapshots, layer.Source)
			}
		}
	}
	if !mode.Check && !mode.PreviewNoCommit && mode.PrepareInstall == nil && (len(desiredFiles) > 0 || mode.CommitScope != nil) {
		for _, layer := range ec.PresentLayers() {
			if !layer.Source.IsWritable() && !mode.ExplicitOrganization {
				continue
			}
			snapshot, ok := configSnapshots[layer.Source]
			if !ok || !snapshot.generation.Exists {
				continue
			}
			desiredFiles = append(desiredFiles, dependencytxn.DesiredFile{Path: snapshot.path, Expected: snapshot.generation, ExpectedMode: snapshot.expectedMode, Bytes: snapshot.bytes, Mode: snapshot.mode})
		}
		for _, edit := range stagedEdits {
			if _, err := validateStagedConfigPathIdentity(edit); err != nil {
				return nil, changed, nil, err
			}
		}
		for _, file := range desiredFiles {
			if dependencytxn.ClassifyDestination(file.Path) != dependencytxn.AuthorityLegacy {
				// Managed layer directories are created below the captured
				// layer root so a replaced or symlinked .agents cannot
				// redirect the creation into another tree.
				if err := dependencytxn.EnsureDestinationDir(file.Path); err != nil {
					return nil, changed, nil, fmt.Errorf("create dependency destination directory: %w", err)
				}
				continue
			}
			if err := os.MkdirAll(filepath.Dir(file.Path), 0o755); err != nil {
				return nil, changed, nil, fmt.Errorf("create dependency destination directory: %w", err)
			}
		}
		reads, err := effectiveReadAssertions(ec, stagedEdits, stagedLocks)
		if err != nil {
			return nil, changed, nil, err
		}
		reads = append(reads, mode.CommitReads...)
		if mode.CommitScope != nil && len(desiredFiles) == 0 {
			return nil, changed, nil, errors.New("owned cleanup dependency transaction has no desired files")
		}
		commitOptions := []dependencytxn.Option{dependencytxn.WithReadAssertions(reads)}
		if mode.CommitScope != nil {
			commitOptions = append(commitOptions, dependencytxn.WithCommitScope(mode.CommitScope))
		}
		commitStarted := time.Now()
		commitResult, err := CommitDependencyTransaction(ctx, stateDir, desiredFiles, commitOptions...)
		if err != nil {
			slog.Error("lock transaction commit failed", "files", len(desiredFiles), "duration_ms", time.Since(commitStarted).Milliseconds(), "error", err)
			return nil, changed, nil, fmt.Errorf("commit dependency config and locks: %w", err)
		}
		slog.Info("lock transaction commit completed", "files", len(desiredFiles), "changed", len(commitResult.Changed), "duration_ms", time.Since(commitStarted).Milliseconds())
	} else {
		slog.Debug("lock transaction commit skipped", "check", mode.Check, "preview", mode.PreviewNoCommit, "files", len(desiredFiles))
	}
	if mode.ExplicitOrganization && organizationRequiresLock && !mode.Check {
		verificationStarted := time.Now()
		if err := config.ValidateOrganizationTrustUnit(ec.Organization.Path, true, false); err != nil {
			slog.Error("organization lock verification failed", "duration_ms", time.Since(verificationStarted).Milliseconds(), "error", err)
			return nil, changed, nil, fmt.Errorf("verify resulting organization config and lock: %w", err)
		}
		slog.Info("organization lock verification completed", "duration_ms", time.Since(verificationStarted).Milliseconds())
	}
	if mode.PrepareInstall == nil && !mode.PreviewNoCommit {
		for path, data := range LockDesired {
			lockExpectations[path] = dependencytxn.Generation{Exists: true, Digest: dependencytxn.Digest(data)}
		}
	}
	validateExactLocks := func() error {
		paths := make([]string, 0, len(lockExpectations))
		for path := range lockExpectations {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		for _, path := range paths {
			got, err := dependencytxn.ReadGeneration(path)
			if err != nil {
				return fmt.Errorf("read exact lock generation %s: %w", path, err)
			}
			if got != lockExpectations[path] {
				return fmt.Errorf("%w: exact lock changed at %s", dependencytxn.ErrGenerationConflict, path)
			}
		}
		return nil
	}

	option := catalog.WithVerifiedExactSnapshots(exactSnapshot(&set, validateExactLocks), set.catalogs)
	hasExactConsumers := len(set.byIdentity) > 0
	resultLease = func(ctx context.Context) (func(), error) {
		if !hasExactConsumers {
			return func() {}, nil
		}
		var (
			release func()
			err     error
		)
		if mode.Check || mode.Offline {
			release, err = cache.AcquireExactGitNamespaceReadOnlyLeaseWithContext(ctx)
		} else {
			release, err = cache.AcquireExactGitNamespaceLeaseWithContext(ctx)
		}
		if err != nil {
			return nil, err
		}
		if err := validateExactLocks(); err != nil {
			release()
			return nil, err
		}
		return func() {
			exactSnapshotMu.Lock()
			leases := fallbackReleases
			fallbackReleases = nil
			exactSnapshotMu.Unlock()
			for i := len(leases) - 1; i >= 0; i-- {
				leases[i]()
			}
			release()
		}, nil
	}
	if mode.PrepareInstall != nil {
		if err := dependencytxn.ValidateReadAssertions(mode.PrepareInstall.reads); err != nil {
			return nil, changed, nil, err
		}
		mode.PrepareInstall.ctx = ctx
		mode.PrepareInstall.discoveryConfig = ec.Merged
		mode.PrepareInstall.release = releaseSnapshotLease
		releaseSnapshotLease = nil
	}
	if mode.UpgradeResult != nil && !checkHasDrift {
		mode.UpgradeResult.CheckUpgradeErr = checkUpgradeErr
	}
	return option, changed, resultLease, nil
}

type reconciledDocument struct {
	doc      lockfile.Document
	stats    lockReconcileStats
	err      error
	acquired []AcquiredRegistry
}

// deferredLayerWrite captures one layer's post-reconcile write decision so
// plugin layers can finish after the shared selection plan exists.
type deferredLayerWrite struct {
	layer         config.LayerResult
	scope         lockfile.Scope
	lockPath      string
	remote        []config.RegistryEntry
	doc           lockfile.Document
	stats         lockReconcileStats
	gitFresh      bool
	current       *lockfile.Document
	generation    dependencytxn.Generation
	exists        bool
	implicitOrg   bool
	selected      bool
	hasStagedLock bool
	operation     lockfile.Operation
	job           *pluginDeferred
}

func runRegistryJobs(count int, run func(int) error) error {
	started := time.Now()
	jobs := make(chan int)
	errs := make([]error, count)
	var workers sync.WaitGroup
	for range min(4, count) {
		workers.Go(func() {
			for i := range jobs {
				errs[i] = run(i)
			}
		})
	}
	for i := range count {
		jobs <- i
	}
	close(jobs)
	workers.Wait()
	err := errors.Join(errs...)
	slog.Debug("registry jobs completed", "registries", count, "concurrency", min(4, count), "duration_ms", time.Since(started).Milliseconds(), "success", err == nil)
	return err
}

func gitReconciliationDocument(scope lockfile.Scope, current *lockfile.Document) lockfile.Document {
	doc := lockfile.Document{APIVersion: lockfile.APIVersionV2, Scope: scope}
	if current != nil {
		doc.Marketplaces = current.Marketplaces
	}
	return doc
}

// pluginDeferred carries one layer's postponed plugin finalization: the
// partially reconciled document plus the acquisition state the plan-driven
// finalize step needs once every layer's snapshots are known.
type pluginDeferred struct {
	doc            lockfile.Document
	pending        []pendingFormatRoot
	acquired       []AcquiredRegistry
	decls          []config.SourceDecl
	old            map[string]lockfile.GitRegistry
	grouped        map[string]remoteGroup
	upgrade        bool
	readOnly       bool
	allowed        *[]string
	retainedFormat bool
	freshBase      bool
	current        *lockfile.Document
}

// finish completes the deferred plugin work after the shared selection plan
// is known: plugin-v1 manifests render the plan, external records are
// acquired, and the document is normalized and compared for freshness.
func (p *pluginDeferred) finish(ctx context.Context, plan catalog.PluginSelectionPlan, layer config.Source) (lockfile.Document, bool, error) {
	doc := p.doc
	externals, err := finalizePluginRoots(ctx, p.pending, p.decls, plan, layer, p.old, p.upgrade, p.readOnly, p.allowed)
	if err != nil {
		return doc, false, err
	}
	doc.Registries = append(doc.Registries, externals...)
	// External records are produced outside the configured-source groups,
	// so their addition, removal, or change must mark the document stale
	// itself.
	fresh := p.freshBase
	oldExternals := map[string]lockfile.GitRegistry{}
	for identity, registry := range p.old {
		if _, ok := p.grouped[identity]; !ok && pipeline.AllRootsPluginV1(registry) {
			oldExternals[registry.URL+"\x00"+registry.Roots[0].Path] = registry
		}
	}
	newExternals := map[string]lockfile.GitRegistry{}
	for _, registry := range externals {
		newExternals[registry.URL+"\x00"+registry.Roots[0].Path] = registry
	}
	if !reflect.DeepEqual(oldExternals, newExternals) {
		fresh = false
	}
	if p.retainedFormat {
		// The retained format group's external records are not recomputed
		// offline; carry them forward unchanged like read-only reconciliation.
		for identity, registry := range p.old {
			if _, configured := p.grouped[identity]; configured || !pipeline.AllRootsPluginV1(registry) {
				continue
			}
			present := false
			for _, existing := range doc.Registries {
				if existing.URL == registry.URL && existing.Ref == registry.Ref && len(existing.Roots) == len(registry.Roots) && existing.Roots[0].Path == registry.Roots[0].Path {
					present = true
					break
				}
			}
			if !present {
				doc.Registries = append(doc.Registries, registry)
			}
		}
	}
	for _, result := range p.acquired {
		doc.Registries = append(doc.Registries, result.Registry)
	}
	normalized, err := lockfile.Normalize(doc)
	if err == nil && p.current != nil {
		if currentNormalized, normErr := lockfile.Normalize(*p.current); normErr == nil && reflect.DeepEqual(normalized, currentNormalized) {
			fresh = true
		}
	}
	return normalized, fresh, err
}

func reconcileLayerDocument(ctx context.Context, scope lockfile.Scope, entries []config.RegistryEntry, decls []config.SourceDecl, current *lockfile.Document, operation lockfile.Operation, selection lockfile.UpgradeSelection, offline, readOnly bool, allowed *[]string, beforeSnapshot func() error) (reconciledDocument, bool, *pluginDeferred) {
	doc := gitReconciliationDocument(scope, current)
	stats := lockReconcileStats{}
	fail := func(err error) (reconciledDocument, bool, *pluginDeferred) {
		return reconciledDocument{stats: stats, err: err}, false, nil
	}
	old := map[string]lockfile.GitRegistry{}
	if current != nil {
		for _, registry := range current.Registries {
			old[gitLockIdentity(registry.URL, registry.Ref)] = registry
		}
	}
	grouped := groupRemoteEntries(entries)
	identities := make([]string, 0, len(grouped))
	for identity := range grouped {
		identities = append(identities, identity)
	}
	sort.Strings(identities)
	var acquisitions []registryAcquireJob
	var pending []pendingFormatRoot
	retainedFormat := false
	fresh := current != nil
	for _, identity := range identities {
		group := grouped[identity]
		locked, ok := old[identity]
		rootRequirements := make([]lockfile.GitRootRequirement, 0, len(group.entries))
		for _, entry := range group.entries {
			rootPath := entry.Path
			if rootPath == "" {
				rootPath = "."
			}
			rootRequirements = append(rootRequirements, lockfile.GitRootRequirement{Path: rootPath, SourceHarness: entry.SourceHarness})
		}
		upgrade := operation == lockfile.OperationUpgrade && selection.SelectsGit(lockfile.GitRequirement{URL: group.canonical, Ref: group.ref, Roots: rootRequirements})
		hasFormat := false
		for _, entry := range group.entries {
			if entry.Format != "" {
				hasFormat = true
			}
		}
		if ok && !upgrade && !hasFormat {
			if projected, matches := lockfile.ProjectGitRoots(locked.Roots, rootRequirements); matches {
				if len(projected) != len(locked.Roots) {
					fresh = false
				}
				locked.Roots = projected
				doc.Registries = append(doc.Registries, locked)
				stats.retained++
				continue
			}
		}
		fresh = false
		if offline {
			if hasFormat && ok && !upgrade {
				// Offline cannot recompute a plugin manifest; keep the record
				// and let snapshot verification report any drift.
				locked.Roots = projectedRoots(locked.Roots, rootRequirements)
				doc.Registries = append(doc.Registries, locked)
				stats.retained++
				retainedFormat = true
				continue
			}
			return fail(&LockLifecycleError{Code: "lock.offline-resolution", Scope: scope, Err: errors.New("offline mode cannot resolve a stale lock")})
		}
		job := registryAcquireJob{group: group}
		// A plugin manifest commits to the resolved selection, so a format
		// group is rebuilt each sync from the PINNED commit — the lock stays
		// exact instead of tracking the ref.
		if ok && !upgrade && hasFormat {
			job.pinned = &locked
		} else if ok && upgrade && !hasFormat {
			lockedCopy := locked
			job.existing = &lockedCopy
			job.rootRequirements = rootRequirements
		}
		acquisitions = append(acquisitions, job)
	}
	var acquired []AcquiredRegistry
	if len(acquisitions) > 0 {
		if err := beforeSnapshot(); err != nil {
			return fail(err)
		}
		acquired = make([]AcquiredRegistry, len(acquisitions))
		err := runRegistryJobs(len(acquisitions), func(i int) error {
			job := acquisitions[i]
			result, err := acquireLockedRegistryJob(ctx, job)
			acquired[i] = result
			return err
		})
		if err != nil {
			return fail(err)
		}
		// Format roots are finalized after every acquisition so collection
		// edges discovered in any source of the layer bind identically.
		for i := range acquired {
			result := &acquired[i]
			for j := range result.pending {
				result.pending[j].snapshot = result.Snapshots[result.pending[j].rootPath]
				result.pending[j].oid = result.OID
				result.pending[j].registry = &result.Registry
				result.pending[j].group = acquisitions[i].group
			}
			pending = append(pending, result.pending...)
		}
		stats.acquired += len(acquired)
	}
	if len(old) != len(grouped) {
		fresh = false
	}
	if len(pending) > 0 || hasDirectoryFormatSource(decls) {
		// The plugin-v1 manifests render the resolver's own selection, which
		// needs every layer's snapshots; finalization is deferred until the
		// shared plan is built after all layers reconcile.
		return reconciledDocument{doc: doc, stats: stats, acquired: acquired}, false, &pluginDeferred{
			doc: doc, pending: pending, acquired: acquired, decls: decls,
			old: old, grouped: grouped, upgrade: operation == lockfile.OperationUpgrade,
			readOnly: readOnly, allowed: allowed, retainedFormat: retainedFormat,
			freshBase: fresh, current: current,
		}
	}
	if retainedFormat {
		// The retained format group's external records are not recomputed
		// offline; carry them forward unchanged like read-only reconciliation.
		for identity, registry := range old {
			if _, configured := grouped[identity]; configured || !pipeline.AllRootsPluginV1(registry) {
				continue
			}
			present := false
			for _, existing := range doc.Registries {
				if existing.URL == registry.URL && existing.Ref == registry.Ref && len(existing.Roots) == len(registry.Roots) && existing.Roots[0].Path == registry.Roots[0].Path {
					present = true
					break
				}
			}
			if !present {
				doc.Registries = append(doc.Registries, registry)
			}
		}
	}
	for _, result := range acquired {
		doc.Registries = append(doc.Registries, result.Registry)
	}
	normalized, err := lockfile.Normalize(doc)
	if err == nil && current != nil {
		if currentNormalized, normErr := lockfile.Normalize(*current); normErr == nil && reflect.DeepEqual(normalized, currentNormalized) {
			fresh = true
		}
	}
	return reconciledDocument{doc: normalized, stats: stats, err: err, acquired: acquired}, fresh, nil
}

type registryAcquireJob struct {
	group            remoteGroup
	pinned           *lockfile.GitRegistry
	existing         *lockfile.GitRegistry
	rootRequirements []lockfile.GitRootRequirement
}

func acquireLockedRegistryJob(ctx context.Context, job registryAcquireJob) (AcquiredRegistry, error) {
	if job.pinned == nil && job.existing != nil {
		if existingOID, err := cache.ParseGitOID(job.existing.Commit.String()); err == nil {
			resolved, err := cache.ResolveExactGitRefWithHintContext(ctx, job.group.canonical, job.group.fetchURL, job.group.ref, existingOID)
			if err != nil {
				return AcquiredRegistry{}, fmt.Errorf("resolve exact Git ref %s@%s: %w", job.group.canonical, job.group.ref, err)
			}
			if resolved.String() == existingOID.String() {
				if projected, matches := lockfile.ProjectGitRoots(job.existing.Roots, job.rootRequirements); matches {
					currentSchema := true
					for _, root := range projected {
						if root.RevisionSchema != lockfile.CurrentRevisionSchema {
							currentSchema = false
							break
						}
					}
					if currentSchema {
						reused := *job.existing
						reused.Roots = projected
						return AcquiredRegistry{Registry: reused, OID: resolved}, nil
					}
				}
			}
			// The ref resolved to a different commit or needs root rebuild:
			// reuse the already-resolved commit OID without fetching again.
			commit, err := lockfile.ParseGitOID(resolved.String())
			if err != nil {
				return AcquiredRegistry{}, err
			}
			pinned := lockfile.GitRegistry{URL: job.group.canonical, Ref: job.group.ref, Commit: commit}
			return AcquireLockedRegistry(ctx, job.group.canonical, job.group.fetchURL, job.group.ref, job.group.entries, &pinned)
		}
	}
	return AcquireLockedRegistry(ctx, job.group.canonical, job.group.fetchURL, job.group.ref, job.group.entries, job.pinned)
}

type AcquiredRegistry struct {
	Registry  lockfile.GitRegistry
	Snapshots map[string]string
	OID       cache.GitOID
	pending   []pendingFormatRoot
}

// pendingFormatRoot defers a format root's manifest build until every
// acquisition of the layer completed, so collection edges bind identically
// to the final snapshot set.
type pendingFormatRoot struct {
	entry    config.RegistryEntry
	group    remoteGroup
	rootPath string
	snapshot string
	oid      cache.GitOID
	registry *lockfile.GitRegistry
}

func projectedRoots(roots []lockfile.GitRoot, requirements []lockfile.GitRootRequirement) []lockfile.GitRoot {
	projected, matches := lockfile.ProjectGitRoots(roots, requirements)
	if !matches {
		return roots
	}
	return projected
}

func hasDirectoryFormatSource(decls []config.SourceDecl) bool {
	for _, decl := range decls {
		if decl.Format != "" && decl.Kind == config.V4SourceDirectory {
			return true
		}
	}
	return false
}

type remoteGroup struct {
	canonical, fetchURL, ref string
	entries                  []config.RegistryEntry
}

func groupRemoteEntries(entries []config.RegistryEntry) map[string]remoteGroup {
	groups := map[string]remoteGroup{}
	for _, entry := range entries {
		canonical, _ := CanonicalRegistryURL(entry.URL)
		identity := gitLockIdentity(canonical, entry.Ref)
		group := groups[identity]
		group.canonical, group.fetchURL, group.ref = canonical, entry.URL, entry.Ref
		group.entries = append(group.entries, entry)
		groups[identity] = group
	}
	return groups
}

func AcquireLockedRegistry(ctx context.Context, canonical, fetchURL, ref string, entries []config.RegistryEntry, pinned *lockfile.GitRegistry) (AcquiredRegistry, error) {
	if err := ctx.Err(); err != nil {
		return AcquiredRegistry{}, err
	}
	var oid cache.GitOID
	if pinned != nil {
		parsed, err := cache.ParseGitOID(pinned.Commit.String())
		if err != nil {
			return AcquiredRegistry{}, err
		}
		oid = parsed
		ref = pinned.Ref
	} else {
		resolved, err := cache.ResolveExactGitRefWithContext(ctx, canonical, fetchURL, ref)
		if err != nil {
			return AcquiredRegistry{}, fmt.Errorf("resolve exact Git ref %s@%s: %w", canonical, ref, err)
		}
		oid = resolved
	}
	commit, err := lockfile.ParseGitOID(oid.String())
	if err != nil {
		return AcquiredRegistry{}, err
	}
	result := AcquiredRegistry{Snapshots: make(map[string]string), OID: oid}
	registry := lockfile.GitRegistry{URL: canonical, Ref: ref, Commit: commit}
	seen := map[string]bool{}
	builtRequirements := map[lockfile.GitRootRequirement]bool{}
	for _, entry := range entries {
		rootPath, rootErr := cache.NormalizeExactGitRoot(entry.Path)
		if rootErr != nil {
			return AcquiredRegistry{}, fmt.Errorf("%w: unsafe configured root %q", sourcerevision.ErrPathEscape, entry.Path)
		}
		snapshot, found := result.Snapshots[rootPath]
		if !found {
			snapshot, err = cache.AcquireExactGitWithRootContext(ctx, canonical, fetchURL, oid, rootPath)
			if err != nil {
				return AcquiredRegistry{}, fmt.Errorf("acquire exact Git snapshot %s root %q: %w", oid.String(), rootPath, err)
			}
			result.Snapshots[rootPath] = snapshot
			if LockSnapshotAcquiredHook != nil {
				LockSnapshotAcquiredHook()
			}
		}
		if entry.Format != "" {
			result.pending = append(result.pending, pendingFormatRoot{entry: entry, rootPath: rootPath})
			continue
		}
		// Requested policies stay distinct even when their resolved harness matches.
		requirement := lockfile.GitRootRequirement{Path: rootPath, SourceHarness: entry.SourceHarness}
		if builtRequirements[requirement] {
			continue
		}
		built, err := sourcerevision.BuildWithContext(ctx, sourcerevision.Input{SnapshotRoot: snapshot, RootPath: rootPath, SourceHarness: entry.SourceHarness})
		if err != nil {
			return AcquiredRegistry{}, fmt.Errorf("build source revision for %s/%s: %w", canonical, rootPath, err)
		}
		builtRequirements[requirement] = true
		key := rootPath + "\x00" + built.SourceHarness
		if seen[key] {
			continue
		}
		seen[key] = true
		root := lockfile.GitRoot{Path: rootPath, SourceHarness: built.SourceHarness, RevisionSchema: built.Manifest.SchemaVersion, RevisionDigest: lockfile.Digest(built.Manifest.RevisionDigest)}
		root.Resources = revisionResources(built)
		registry.Roots = append(registry.Roots, root)
	}
	result.Registry = registry
	return result, nil
}

func revisionResources(built sourcerevision.Result) []lockfile.GitResource {
	var out []lockfile.GitResource
	for _, resource := range built.Manifest.Resources {
		if resource.ArchiveDigest == "" {
			continue
		}
		support := make(map[string]lockfile.Digest, len(resource.SupportFiles))
		for name, digest := range resource.SupportFiles {
			support[name] = lockfile.Digest(digest)
		}
		out = append(out, lockfile.GitResource{Kind: resource.Kind, Name: resource.Name, ContentDigest: lockfile.Digest(resource.ContentDigest), ArchiveDigest: lockfile.Digest(resource.ArchiveDigest), SupportFiles: support})
	}
	return out
}

func writableV1RequiresUpgrade(scope lockfile.Scope, mode LockMode) bool {
	if mode.ReadOnlyDependencies() {
		return false
	}
	return scope != lockfile.ScopeOrganization || mode.ExplicitOrganization
}

func unselectedLayerIsFresh(ctx context.Context, planner *pluginPlanSource, registries []config.RegistryEntry, decls []config.SourceDecl, doc lockfile.Document, layer config.Source) bool {
	return documentMatchesEntries(doc, registries, expectedExternalIdentities(ctx, planner, decls, doc, layer))
}

// expectedExternalIdentities computes the registry identities the current
// configuration requires as external catalog-entry records, so doc matching
// can exempt exactly those, and nothing else, from the configured-source
// identity match.
func expectedExternalIdentities(ctx context.Context, planner *pluginPlanSource, decls []config.SourceDecl, doc lockfile.Document, layer config.Source) map[string]bool {
	if len(pipeline.FormatSourceEntries(decls)) == 0 {
		return nil
	}
	plan, errs, err := planner.get(ctx)
	if err != nil || len(pipeline.PluginPlanErrors(errs)) > 0 {
		return map[string]bool{}
	}
	contexts, err := pipeline.BuildPluginLockContexts(plan, decls, doc, layer)
	if err != nil {
		return map[string]bool{}
	}
	return contexts.ExternalIdentities()
}

func documentMatchesEntries(doc lockfile.Document, entries []config.RegistryEntry, expected map[string]bool) bool {
	groups := groupRemoteEntries(entries)
	registries := make([]lockfile.GitRegistry, 0, len(doc.Registries))
	for _, registry := range doc.Registries {
		identity := gitLockIdentity(registry.URL, registry.Ref)
		if _, wanted := groups[identity]; !wanted {
			if pipeline.ExpectedExternalRecord(registry, expected) {
				continue
			}
			return false
		}
		registries = append(registries, registry)
	}
	if len(registries) != len(groups) {
		return false
	}
	if !pipeline.ExpectedExternalsLocked(doc.Registries, expected) {
		return false
	}
	for _, registry := range registries {
		group, ok := groups[gitLockIdentity(registry.URL, registry.Ref)]
		if !ok {
			return false
		}
		projected, matches := ProjectLockedRoots(registry.Roots, group.entries)
		if !matches || len(projected) != len(registry.Roots) {
			return false
		}
	}
	return true
}

func ProjectLockedRoots(roots []lockfile.GitRoot, entries []config.RegistryEntry) ([]lockfile.GitRoot, bool) {
	requirements := make([]lockfile.GitRootRequirement, len(entries))
	for i, entry := range entries {
		requirements[i] = lockfile.GitRootRequirement{Path: entry.Path, SourceHarness: entry.SourceHarness}
	}
	return lockfile.ProjectGitRoots(roots, requirements)
}

func addLayerSnapshots(ctx context.Context, set *ExactLockSet, source config.Source, entries []config.RegistryEntry, decls []config.SourceDecl, doc lockfile.Document, offline, readOnly bool, warningSink *[]error, planner *pluginPlanSource) (resultErr error) {
	started := time.Now()
	verified := 0
	defer func() {
		attrs := []any{"scope", lockScopeForSource(source), "registries", len(doc.Registries), "verified", verified, "offline", offline, "duration_ms", time.Since(started).Milliseconds()}
		if resultErr != nil {
			attrs = append(attrs, "error", resultErr)
			slog.Error("lock snapshot verification failed", attrs...)
			return
		}
		slog.Debug("lock snapshot verification completed", attrs...)
	}()
	fetchURLFor, err := newFetchURLResolver(entries)
	if err != nil {
		return err
	}
	var pluginContexts *pipeline.PluginLockContexts
	if len(pipeline.FormatSourceEntries(decls)) > 0 && planner != nil {
		plan, planErrs, planErr := planner.get(ctx)
		if planErr != nil {
			return planErr
		}
		if hard := pipeline.PluginPlanErrors(planErrs); len(hard) > 0 {
			return errors.Join(hard...)
		}
		contexts, ctxErr := pipeline.BuildPluginLockContexts(plan, decls, doc, source)
		if ctxErr != nil {
			return ctxErr
		}
		pluginContexts = contexts
	}
	results := make([]struct {
		locked   LockedGit
		catalogs map[string]map[string]*catalog.Catalog
		warnings []error
		verified int
	}, len(doc.Registries))
	err = runRegistryJobs(len(doc.Registries), func(i int) error {
		registry := doc.Registries[i]
		result := &results[i]
		result.catalogs = make(map[string]map[string]*catalog.Catalog)
		cacheOID, err := cache.ParseGitOID(registry.Commit.String())
		if err != nil {
			return err
		}
		result.locked = LockedGit{
			Canonical: registry.URL,
			fetchURL:  fetchURLFor(registry),
			ref:       registry.Ref,
			commit:    registry.Commit,
			snapshots: make(map[string]string),
		}
		roots := registry.Roots
		if len(roots) == 0 {
			roots = []lockfile.GitRoot{{Path: "."}}
		}
		for _, root := range roots {
			rootPath, err := cache.NormalizeExactGitRoot(root.Path)
			if err != nil {
				return err
			}
			var snapshot string
			consume := func(path string) error {
				snapshot = path
				if len(registry.Roots) == 0 {
					return nil
				}
				rootResult, verifyErr := sourcerevision.VerifyLockedGitRootWithContext(ctx, path, root, pluginContexts.PluginContextFor(registry, root))
				if verifyErr != nil {
					return &LockLifecycleError{Code: "lock.manifest-mismatch", Err: fmt.Errorf("verify %s@%s root %q: %w", registry.URL, registry.Commit.String(), root.Path, verifyErr)}
				}
				if rootResult.Catalog != nil {
					catalogPath := filepath.Join(path, filepath.FromSlash(rootPath))
					if result.catalogs[catalogPath] == nil {
						result.catalogs[catalogPath] = make(map[string]*catalog.Catalog)
					}
					result.catalogs[catalogPath][root.SourceHarness] = rootResult.Catalog
				}
				for _, warning := range rootResult.Warnings {
					result.warnings = append(result.warnings, error(warning))
				}
				result.verified++
				return nil
			}
			if !offline && !readOnly {
				err = cache.WithAcquiredExactGitRoot(ctx, registry.URL, fetchURLFor(registry), cacheOID, rootPath, consume)
			} else {
				err = cache.WithExactGitReadOnlyRoot(ctx, registry.URL, cacheOID, rootPath, consume)
			}
			if err != nil {
				var lifecycleErr *LockLifecycleError
				if errors.As(err, &lifecycleErr) {
					return err
				}
				code := "lock.snapshot-unavailable"
				if offline {
					code = "lock.offline-snapshot-missing"
				}
				return &LockLifecycleError{Code: code, Err: err}
			}
			result.locked.snapshots[rootPath] = snapshot
		}
		return nil
	})
	for _, result := range results {
		verified += result.verified
	}
	if err != nil {
		return err
	}
	for _, result := range results {
		locked := result.locked
		set.BySource[sourceLockKey(source, locked.Canonical, locked.ref)] = locked
		identity := gitLockIdentity(locked.Canonical, locked.ref)
		set.byIdentity[identity] = append(set.byIdentity[identity], locked)
		if set.catalogs == nil {
			set.catalogs = make(map[string]map[string]*catalog.Catalog)
		}
		for path, catalogs := range result.catalogs {
			if set.catalogs[path] == nil {
				set.catalogs[path] = make(map[string]*catalog.Catalog)
			}
			for harness, loaded := range catalogs {
				set.catalogs[path][harness] = loaded
			}
		}
		if warningSink != nil {
			*warningSink = append(*warningSink, result.warnings...)
		}
	}
	return nil
}

// layerLockDestination returns the validated lock destination of a present
// layer, derived from the config path captured in its snapshot when there is
// one.
func layerLockDestination(layer config.LayerResult, snapshots map[config.Source]configTransactionSnapshot) (string, error) {
	configPath := layer.Path
	if snapshot, ok := snapshots[layer.Source]; ok {
		configPath = snapshot.path
	}
	lockPath, err := lockfile.PathForConfig(configPath)
	if err != nil {
		name := "lock.yaml"
		if lockScopeForSource(layer.Source) == lockfile.ScopeLocal {
			name = "lock.local.yaml"
		}
		lockPath = filepath.Join(filepath.Dir(configPath), name)
	}
	destination, err := rejectGeneratedLockSymlink(lockPath)
	if err != nil {
		return "", fmt.Errorf("resolve lock destination %s: %w", lockPath, err)
	}
	return destination, nil
}

// unrecordedLayerRegistrations is one selected writable layer that binds
// resource-free Marketplace registrations its deployed lock does not
// identify yet, with their canonical endpoints in binding order.
type unrecordedLayerRegistrations struct {
	layer     config.LayerResult
	scope     lockfile.Scope
	endpoints []string
}

// unrecordedWritableMarketplaceRegistrations lists, in layer order, every
// selected writable layer with resource-free registrations that lack a lock
// identity record. The organization layer is never writable here, and the
// bootstrap producer remains the authority on what each lock records.
func unrecordedWritableMarketplaceRegistrations(ec config.EffectiveConfig, selected map[lockfile.Scope]bool) []unrecordedLayerRegistrations {
	var found []unrecordedLayerRegistrations
	for _, layer := range ec.PresentLayers() {
		scope := lockScopeForSource(layer.Source)
		if !layer.Source.IsWritable() || selected != nil && !selected[scope] {
			continue
		}
		var endpoints []string
		collect := func(entries []config.MarketplaceEntry) {
			for _, entry := range entries {
				if entry.InstanceID == "" && len(entry.Resources) == 0 {
					endpoints = append(endpoints, entry.URL)
				}
			}
		}
		if layer.Config != nil {
			collect(layer.Config.Marketplaces)
		}
		if layer.Local != nil {
			collect(layer.Local.Marketplaces)
		}
		if len(endpoints) > 0 {
			found = append(found, unrecordedLayerRegistrations{layer: layer, scope: scope, endpoints: endpoints})
		}
	}
	return found
}

// unrecordedRegistrationRefusals reports every selected writable layer whose
// resource-free registrations have no lock identity record in check mode;
// locked modes refuse the first existing lock as stale. A locked mode decides from
// the evidence the layer was bound against: a layer bound without any
// deployed lock keeps its missing-lock refusal.
func unrecordedRegistrationRefusals(ec config.EffectiveConfig, snapshots map[config.Source]configTransactionSnapshot, mode LockMode) (int, error) {
	boundToDeployedLock := func(read config.ConfigRead) bool { return read.AcquisitionLock }
	var refusals []error
	for _, unrecorded := range unrecordedWritableMarketplaceRegistrations(ec, mode.Selects) {
		if mode.Locked && !slices.ContainsFunc(unrecorded.layer.Reads, boundToDeployedLock) {
			continue
		}
		lockPath, err := layerLockDestination(unrecorded.layer, snapshots)
		if err != nil {
			return 0, err
		}
		code := "lock.stale"
		if mode.Check {
			code = "lock.change-required"
		}
		slog.Debug("marketplace registration has no lock identity record", "code", code, "scope", unrecorded.scope, "lock", lockPath, "endpoints", unrecorded.endpoints)
		refusal := &LockLifecycleError{Code: code, Scope: unrecorded.scope, Path: lockPath, Err: fmt.Errorf("no identity record for resource-free Marketplace registration %s; run 'agent-marketplace lock' to record it", strings.Join(unrecorded.endpoints, ", "))}
		if mode.Locked {
			return 1, refusal
		}
		refusals = append(refusals, refusal)
	}
	return len(refusals), errors.Join(refusals...)
}

func lockScopeForSource(source config.Source) lockfile.Scope {
	switch source {
	case config.Organization:
		return lockfile.ScopeOrganization
	case config.UserPersonal:
		return lockfile.ScopeUser
	case config.RepoCommitted:
		return lockfile.ScopeRepo
	default:
		return lockfile.ScopeLocal
	}
}

func CanonicalRegistryURL(raw string) (string, error) {
	return lockfile.CanonicalGitConfigURL(raw)
}

// newFetchURLResolver resolves the fetch URL of a locked registry. A ref bump
// rewrites the configured ref before the prior document is re-verified, so the
// exact (canonical, ref) key can miss while the same repository remains
// configured. Any entry for the canonical URL provides a valid fetch URL for
// the recorded commit. External plugin records with no configured entry fall
// back to the locked canonical URL, already a reachable origin.
func newFetchURLResolver(entries []config.RegistryEntry) (func(lockfile.GitRegistry) string, error) {
	byIdentity := map[string]string{}
	byCanonical := map[string]string{}
	for _, entry := range entries {
		canonical, err := CanonicalRegistryURL(entry.URL)
		if err != nil {
			return nil, err
		}
		byIdentity[gitLockIdentity(canonical, entry.Ref)] = entry.URL
		if _, seen := byCanonical[canonical]; !seen {
			byCanonical[canonical] = entry.URL
		}
	}
	return func(registry lockfile.GitRegistry) string {
		if url, ok := byIdentity[gitLockIdentity(registry.URL, registry.Ref)]; ok {
			return url
		}
		if url, ok := byCanonical[registry.URL]; ok {
			return url
		}
		return registry.URL
	}, nil
}

// allowedRegistries exposes the merged allowlist of the effective
// configuration for external catalog-entry policy checks.
func allowedRegistries(ec config.EffectiveConfig) *[]string {
	if ec.Merged == nil {
		return nil
	}
	return ec.Merged.AllowedRegistries
}

func sourceLockKey(source config.Source, canonical, ref string) string {
	return fmt.Sprintf("%d\x00%s\x00%s", source, canonical, ref)
}
func gitLockIdentity(canonical, ref string) string { return canonical + "\x00" + ref }

func gitLockRootIdentity(canonical, ref, root string) string {
	normalized, err := cache.NormalizeExactGitRoot(root)
	if err != nil {
		normalized = root
	}
	return gitLockIdentity(canonical, ref) + "\x00" + normalized
}

// GitRevision returns the exact commit locked for a Git registry occurrence in
// this set, or ok=false for Unlocked or unknown sources (live directories and
// intentionally Unlocked organization sources have no versioned revision).
// When the configured ref does not match a recorded one — a ref bump rewrites
// the configured ref after the lock recorded the old one — a unique commit for
// the canonical repository still identifies the locked revision.
func (set *ExactLockSet) GitRevision(source config.Source, url, ref string) (string, bool) {
	canonical, err := CanonicalRegistryURL(url)
	if err != nil {
		return "", false
	}
	if commit, ok := set.gitRevisionExact(source, canonical, ref); ok {
		return commit, true
	}
	if locked, ok := set.BySource[sourceLockKey(source, canonical, ref)]; ok && locked.Unlocked {
		return "", false
	}
	prefix := canonical + "\x00"
	unique := ""
	for identity, lockedList := range set.byIdentity {
		if !strings.HasPrefix(identity, prefix) {
			continue
		}
		for _, locked := range lockedList {
			if locked.Unlocked {
				continue
			}
			commit := locked.commit.String()
			if unique != "" && unique != commit {
				return "", false
			}
			unique = commit
		}
	}
	if unique == "" {
		return "", false
	}
	return unique, true
}

func (set *ExactLockSet) gitRevisionExact(source config.Source, canonical, ref string) (string, bool) {
	locked, ok := set.BySource[sourceLockKey(source, canonical, ref)]
	if !ok {
		candidates := set.byIdentity[gitLockIdentity(canonical, ref)]
		if len(candidates) != 1 {
			return "", false
		}
		locked = candidates[0]
	}
	if locked.Unlocked {
		return "", false
	}
	return locked.commit.String(), true
}

// snapshotLockMetadata describes the locked registries of jobs, once per
// source, URL, and ref, for resolution of external plugin entries.
func snapshotLockMetadata(jobs []SnapshotJob) []pipeline.LockMetadata {
	seen := make(map[string]bool)
	var metadata []pipeline.LockMetadata
	for _, job := range jobs {
		for _, registry := range job.Doc.Registries {
			key := job.Source.String() + "\x00" + registry.URL + "\x00" + registry.Ref
			if seen[key] {
				continue
			}
			seen[key] = true
			metadata = append(metadata, pipeline.LockMetadata{
				Source:            job.Source,
				Scope:             lockScopeForSource(job.Source),
				URL:               registry.URL,
				Ref:               registry.Ref,
				Commit:            registry.Commit.String(),
				RootPaths:         pipeline.LockRootPaths(registry.Roots),
				SnapshotAvailable: true,
			})
		}
	}
	return metadata
}
