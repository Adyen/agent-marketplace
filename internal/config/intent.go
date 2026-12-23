package config

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"runtime"
	"sort"

	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	telemetryconfig "github.com/Adyen/agent-marketplace/internal/telemetry/config"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/target"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

type Intent struct {
	Layers      [5]LayerIntent
	Errors      []error
	Warnings    []error
	Diagnostics ManagedInstallationDiagnostics
	aborted     bool
}

type LayerIntent struct {
	Source   Source
	Path     string
	Reads    []ConfigRead
	v4       *V4Config
	rootTree *V4Config
	errors   []error
	warnings []error
	rootRead bool
}

type Settings struct {
	Harnesses           []string
	HasTargets          bool
	AllowedRegistries   *[]string
	AllowedMarketplaces *[]string
	Backup              *BackupConfig
	Logging             *LoggingConfig
	UpdateCheck         *UpdateCheckConfig
	Telemetry           *telemetryconfig.TelemetryConfig
	Materialization     *MaterializationConfig
	Requires            *RequiresConfig
}

type SourceKind = V4SourceKind

type SourceDecl struct {
	Kind          SourceKind
	Name          string
	URL           string
	Ref           string
	Path          string
	SourceHarness string
	SourceAdapter string
	PlaceRequests []V4ResourceRequest
	PlaceOnly     bool
	// Format opts a git or directory source into plugin package
	// interpretation; empty keeps loose ingestion.
	Format string
	// All is the source's select-all policy (all: true).
	All bool
	// Required carries the group's normalized required policy: retained only
	// when the group has an actual selection policy, like the runtime adapter.
	Required bool
	// CollectionsInclude names the collections the source's resource group
	// selects (collection/<name> requests).
	CollectionsInclude []string
	// Decisions is the source group's ordered v4 decision stream, used by the
	// plugin lock manifests to commit the declared selection edges.
	Decisions []V4SelectionDecision
}

type SourceDescription struct {
	Name          string
	Kind          SourceKind
	Location      string
	Ref           string
	Path          string
	SourceHarness string
	InstanceID    string
}

type MarketplaceSource struct {
	Name     string
	URL      string
	Requests []V4ResourceRequest
}

type MarketplaceSelectionToSkip struct {
	Source        Source
	SourceName    string
	Locator       string
	URL           string
	Registry      string
	Kind          string
	Name          string
	InstalledName string
}

type Evidence struct {
	Locks  [5]*lockfile.Document
	Reads  []ConfigRead
	errors [5][]error
	reads  [5][]ConfigRead
}

func (e *Evidence) RecordDeployedLock(source Source, doc *lockfile.Document, read ConfigRead) {
	e.Locks[source] = doc
	e.reads[source] = append(e.reads[source], read)
	e.Reads = append(e.Reads, read)
}

var intentLayerOrder = []Source{Organization, UserPersonal, RepoCommitted, RepoPersonal}

func layerForIntentSource(source Source) layerKind {
	switch source {
	case Organization:
		return organizationLayer
	case UserPersonal:
		return userLayer
	case RepoPersonal:
		return localLayer
	default:
		return repoLayer
	}
}

func (l LayerIntent) Present() bool {
	return l.v4 != nil
}

func (l LayerIntent) Err() error {
	return errors.Join(l.errors...)
}

// PlacePreapprovals returns the valid organization layer's exact target grants.
func (l LayerIntent) PlacePreapprovals() []PlacePreapproval {
	if l.Source != Organization || l.v4 == nil || l.Err() != nil {
		return nil
	}
	return clonePlacePreapprovals(l.v4.PlacePreapprovals)
}

func (l LayerIntent) Settings() Settings {
	if l.v4 != nil {
		settings := Settings{
			Harnesses:       cloneV4StringList(l.v4.Harnesses),
			HasTargets:      l.v4.Targets,
			Backup:          l.v4.Backup,
			Logging:         l.v4.Logging,
			UpdateCheck:     l.v4.UpdateCheck,
			Telemetry:       l.v4.Telemetry,
			Materialization: l.v4.Materialization,
			Requires:        l.v4.Requires,
		}
		if l.v4.AllowedRegistries != nil {
			values := cloneV4StringList(*l.v4.AllowedRegistries)
			settings.AllowedRegistries = &values
		}
		if l.v4.AllowedMarketplaces != nil {
			values := cloneV4StringList(*l.v4.AllowedMarketplaces)
			settings.AllowedMarketplaces = &values
		}
		return settings
	}
	return Settings{}
}

func (s Settings) config() *Config {
	harnesses, placeTargets := splitPlaceTargets(s.Harnesses)
	return &Config{
		APIVersion:          APIVersionV4,
		Harnesses:           harnesses,
		PlaceTargets:        placeTargets,
		HasTargets:          s.HasTargets || len(placeTargets) > 0,
		AllowedRegistries:   s.AllowedRegistries,
		AllowedMarketplaces: s.AllowedMarketplaces,
		Backup:              s.Backup,
		Logging:             s.Logging,
		Telemetry:           s.Telemetry,
		Materialization:     s.Materialization,
		Requires:            s.Requires,
	}
}

func splitPlaceTargets(harnesses []string) (compiled, placeTargets []string) {
	if harnesses == nil {
		return nil, nil
	}
	compiled = make([]string, 0, len(harnesses))
	for _, harness := range harnesses {
		if target.IsValid(harness) {
			compiled = append(compiled, harness)
		} else if nameutil.IsTargetIdentifier(harness) {
			placeTargets = append(placeTargets, harness)
		}
	}
	return compiled, placeTargets
}

func (l LayerIntent) DescribeSources() []SourceDescription {
	if l.v4 != nil {
		names := make([]string, 0, len(l.v4.Sources))
		for name := range l.v4.Sources {
			names = append(names, name)
		}
		sort.Strings(names)
		descs := make([]SourceDescription, 0, len(names))
		for _, name := range names {
			src := l.v4.Sources[name]
			desc := SourceDescription{Name: name, Kind: src.Kind, Location: src.URL, Ref: src.Ref, Path: src.Path, SourceHarness: src.SourceHarness}
			if src.Kind == V4SourceMarketplace {
				desc.Location = src.CanonicalURL
			}
			descs = append(descs, desc)
		}
		return descs
	}
	return nil
}

func (l LayerIntent) Sources() []SourceDecl {
	if l.v4 != nil {
		names := make([]string, 0, len(l.v4.Sources))
		for name := range l.v4.Sources {
			names = append(names, name)
		}
		sort.Strings(names)
		decls := make([]SourceDecl, 0, len(names))
		for _, name := range names {
			src := l.v4.Sources[name]
			decl := SourceDecl{Kind: src.Kind, Name: name, Format: src.Format, SourceAdapter: src.SourceAdapter, PlaceOnly: src.SourceAdapter != ""}
			if src.Kind == V4SourceGit {
				decl.URL = src.URL
				decl.Ref = src.Ref
				decl.Path = src.Path
				decl.SourceHarness = src.SourceHarness
			}
			if src.Kind == V4SourceDirectory {
				decl.URL = src.URL
			}
			if src.Kind == V4SourceMarketplace {
				decl.URL = src.CanonicalURL
			}
			if group, ok := l.v4.Groups[name]; ok {
				decl.PlaceRequests = v4PlaceRequests(group)
				decl.PlaceOnly = decl.PlaceOnly || len(decl.PlaceRequests) > 0 &&
					len(effectiveV4Requests(group)) == len(decl.PlaceRequests) && !group.HasAll && !group.HasTags
				decl.Decisions = cloneV4Decisions(group.Decisions)
				if group.HasAll && group.All != nil && *group.All {
					decl.All = true
				}
				if group.Required != nil {
					decl.Required = *group.Required && v4GroupHasSelection(group)
				}
				for _, request := range group.Include {
					if request.Kind == "collection" {
						decl.CollectionsInclude = append(decl.CollectionsInclude, request.Name)
					}
				}
			}
			decls = append(decls, decl)
		}
		return decls
	}
	return nil
}

func (l LayerIntent) acquisitionConfig() *V4Config {
	if l.rootTree != nil {
		return l.rootTree
	}
	return l.v4
}

func (l LayerIntent) NeedsLock() bool {
	if cfg := l.acquisitionConfig(); cfg != nil {
		for name, src := range cfg.Sources {
			if src.Kind == V4SourceGit || cfg.AcquiresMarketplace(name) {
				return true
			}
		}
		return false
	}
	return false
}

func (l LayerIntent) NeedsMarketplaceLock() bool {
	cfg := l.acquisitionConfig()
	if cfg == nil {
		return false
	}
	for name := range cfg.Sources {
		if cfg.AcquiresMarketplace(name) {
			return true
		}
	}
	return false
}

// ValidateDeployedMarketplaceLock reports whether a present acquisition lock
// document is congruent with this layer's v4 Marketplace sources; a nil lock
// or a layer without acquiring Marketplace sources is always congruent.
func (l LayerIntent) ValidateDeployedMarketplaceLock(doc *lockfile.Document) error {
	if !l.NeedsMarketplaceLock() || doc == nil {
		return nil
	}
	_, err := l.bind(doc)
	return err
}

func (l LayerIntent) MarketplaceEndpoints() []string {
	if l.v4 != nil {
		var urls []string
		for _, source := range l.MarketplaceSources() {
			urls = append(urls, source.URL)
		}
		return urls
	}
	return nil
}

func (l LayerIntent) MarketplaceSources() []MarketplaceSource {
	if l.v4 == nil {
		return nil
	}
	names := make([]string, 0, len(l.v4.Sources))
	for name := range l.v4.Sources {
		if l.v4.AcquiresMarketplace(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	sources := make([]MarketplaceSource, 0, len(names))
	for _, name := range names {
		source := MarketplaceSource{Name: name, URL: l.v4.Sources[name].CanonicalURL}
		for _, request := range l.v4.Requests {
			if request.SourceName == name {
				source.Requests = append(source.Requests, request)
			}
		}
		sources = append(sources, source)
	}
	return sources
}

func (l LayerIntent) probeConfig() *Config {
	if l.v4 != nil {
		return &Config{APIVersion: APIVersionV4}
	}
	return nil
}

func (l LayerIntent) bind(doc *lockfile.Document) (*Config, error) {
	return l.bindWithMarketplaceSelectionSkips(doc, nil)
}

func (l LayerIntent) bindWithMarketplaceSelectionSkips(doc *lockfile.Document, skipped []MarketplaceSelectionToSkip) (*Config, error) {
	if l.v4 == nil {
		return nil, nil
	}
	kind := layerForIntentSource(l.Source)
	if l.rootTree != nil {
		if _, err := withoutMarketplaceSelections(l.rootTree, l.Source, skipped).toLegacyConfig(kind, doc, v4AuthoredBinding); err != nil {
			return nil, err
		}
		return withoutMarketplaceSelections(l.v4, l.Source, skipped).toLegacyConfig(kind, doc, v4RootProjectionBinding)
	}
	return withoutMarketplaceSelections(l.v4, l.Source, skipped).toLegacyConfig(kind, doc, v4AuthoredBinding)
}

func (l LayerIntent) hasMarketplacePlaceRequests() bool {
	return l.v4.hasMarketplacePlaceRequests() || l.rootTree.hasMarketplacePlaceRequests()
}

func (l LayerIntent) bindAllowAbsentMarketplaceLock(doc *lockfile.Document) (*Config, error) {
	if l.v4 == nil {
		return nil, nil
	}
	kind := layerForIntentSource(l.Source)
	if l.rootTree != nil {
		if _, err := l.rootTree.toLegacyConfig(kind, doc, v4AllowAbsentMarketplaceLockBinding); err != nil {
			return nil, err
		}
		return l.v4.toLegacyConfig(kind, doc, v4AllowAbsentMarketplaceLockBinding)
	}
	return l.v4.toLegacyConfig(kind, doc, v4AllowAbsentMarketplaceLockBinding)
}

func (l LayerIntent) deployedLock(overlays map[string][]byte) (*lockfile.Document, error) {
	if !l.NeedsMarketplaceLock() {
		return nil, nil
	}
	doc, _, err := readDeployedLock(l.Path, lockfile.Scope(l.Source.LockScope()), overlays)
	if err != nil {
		attachV4ValidationContext(err, l.Path, layerForIntentSource(l.Source))
		attachV4ValidationLockFile(err, l.Path)
	}
	return doc, err
}

func (i Intent) TargetHarnesses() ([]string, Source) {
	repo := i.Layers[RepoCommitted].Settings().config()
	if len(repo.Harnesses) > 0 {
		return append([]string(nil), repo.Harnesses...), RepoCommitted
	}
	user := i.Layers[UserPersonal].Settings().config()
	if user.HasTargets || len(user.Harnesses) > 0 {
		return append([]string{}, user.Harnesses...), UserPersonal
	}
	organization := i.Layers[Organization].Settings().config()
	if len(organization.Harnesses) > 0 || len(organization.PlaceTargets) > 0 {
		return append([]string{}, organization.Harnesses...), i.Layers[Organization].Source
	}
	return nil, SourceUnset
}

func (i Intent) MachineTargetHarnesses() ([]string, Source) {
	user := i.Layers[UserPersonal].Settings().config()
	if user.HasTargets || len(user.Harnesses) > 0 || len(user.PlaceTargets) > 0 {
		return append([]string{}, user.Harnesses...), UserPersonal
	}
	organization := i.Layers[Organization].Settings().config()
	if len(organization.Harnesses) > 0 || len(organization.PlaceTargets) > 0 {
		return append([]string{}, organization.Harnesses...), i.Layers[Organization].Source
	}
	return i.TargetHarnesses()
}

func (i Intent) AllowedRegistries() []string {
	for _, source := range intentLayerOrder {
		allowed := i.Layers[source].Settings().AllowedRegistries
		if allowed != nil {
			return *allowed
		}
	}
	return nil
}

type ExplicitSelection struct {
	Kind ir.ResourceKind
	Name string
}

func (l LayerIntent) ExplicitSelections() []ExplicitSelection {
	if l.v4 == nil {
		return nil
	}
	names := make([]string, 0, len(l.v4.Sources))
	for name := range l.v4.Sources {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []ExplicitSelection
	for _, name := range names {
		if l.v4.Sources[name].Kind == V4SourceMarketplace {
			continue
		}
		for _, request := range effectiveV4Requests(l.v4.Groups[name]) {
			out = append(out, ExplicitSelection{Kind: v4KindToIR(request.Kind), Name: request.Name})
		}
	}
	return out
}

func (i Intent) AllowedMarketplaces() []string {
	for _, source := range intentLayerOrder {
		allowed := i.Layers[source].Settings().AllowedMarketplaces
		if allowed != nil {
			return *allowed
		}
	}
	return nil
}

func readLayerIntent(path, canonical string, data []byte, kind layerKind, overlays map[string][]byte) (LayerIntent, error) {
	li := LayerIntent{Source: sourceForLayer(kind), Path: path}
	organizationPath := ""
	if kind == organizationLayer {
		organizationPath = path
	}
	v4, err := loadV4TreeWithResolvedRoot(path, canonical, true, map[string]bool{}, overlays, data, organizationPath, kind)
	if err != nil {
		return li, err
	}
	if err := v4.validateLayerFields(kind); err != nil {
		return li, err
	}
	li.v4 = v4
	li.Reads = append([]ConfigRead(nil), v4.reads...)
	return li, nil
}

func readRootLayerIntent(path string, data []byte, kind layerKind, resolvedRoot ...string) (LayerIntent, error) {
	resolved := ""
	if len(resolvedRoot) > 0 {
		resolved = resolvedRoot[0]
	}
	li, err := readLayerIntent(path, resolved, data, kind, nil)
	if err != nil {
		return li, err
	}
	canonical := li.Reads[len(li.Reads)-1].Path
	doc, err := parseV4Document(data, canonical, true, kind)
	if err != nil {
		return li, err
	}
	projection := &V4Config{APIVersion: APIVersionV4, Sources: map[string]V4Source{}, Groups: map[string]V4ResourceGroup{}}
	if err := mergeV4Document(projection, doc); err != nil {
		return li, err
	}
	for name := range projection.Groups {
		if _, declared := projection.Sources[name]; !declared {
			projection.Sources[name] = li.v4.Sources[name]
		}
	}
	if err := normalizeV4Tree(projection); err != nil {
		return li, err
	}
	li.rootTree, li.v4 = li.v4, projection
	return li, nil
}

func loadLayerIntent(source Source, path string, kind layerKind, overlays map[string][]byte) LayerIntent {
	li := LayerIntent{Source: source, Path: path}
	canonicalPath, data, readErr := readEffectiveLayer(path, overlays)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return li
		}
		if kind == localLayer {
			li.errors = []error{fmt.Errorf("read local config %q: %w", path, readErr)}
		} else {
			li.errors = []error{readErr}
		}
		return li
	}
	parsed, err := readLayerIntent(path, canonicalPath, data, kind, overlays)
	parsed.rootRead = true
	if err != nil {
		parsed.errors = []error{err}
	}
	return parsed
}

func settingsForLayer(li LayerIntent, kind layerKind) (Settings, error) {
	if err := errors.Join(li.errors...); err != nil {
		return Settings{}, err
	}
	if li.v4 != nil {
		if err := li.v4.validateLayerFields(kind); err != nil {
			return Settings{}, err
		}
	}
	return li.Settings(), nil
}

func loadSettings(path string, kind layerKind) (Settings, error) {
	li := loadLayerIntent(sourceForLayer(kind), path, kind, nil)
	return settingsForLayer(li, kind)
}

func LoadOrganizationSettings() (Settings, error) {
	li, _ := readOrganizationIntent(organizationConfigPath(""))
	return settingsForLayer(li, organizationLayer)
}

func LoadUserSettings() (Settings, error) {
	path, err := globalConfigPath()
	if err != nil {
		return Settings{}, err
	}
	return loadSettings(path, userLayer)
}

func readOrganizationIntent(path string) (LayerIntent, ManagedInstallationDiagnostics) {
	if runtime.GOOS == "windows" {
		li := LayerIntent{Source: SourceUnset, Path: path}
		return li, inspectManagedConfig(path, fs.ErrNotExist, nil, SourceUnset, nil)
	}

	canonicalPath, canonicalErr := canonicalConfigPath(path)
	if canonicalErr != nil {
		if errors.Is(canonicalErr, os.ErrNotExist) {
			li := LayerIntent{Source: SourceUnset, Path: path}
			return li, inspectManagedConfig(path, os.ErrNotExist, nil, SourceUnset, nil)
		}
		li := LayerIntent{Source: Organization, Path: path, errors: []error{canonicalErr}}
		return li, inspectManagedConfig(path, canonicalErr, nil, Organization, li.errors)
	}
	if trustErr := ValidateOrganizationConfigAuthority(path); trustErr != nil {
		li := LayerIntent{Source: Organization, Path: path, errors: []error{trustErr}}
		d := inspectManagedConfig(path, nil, nil, Organization, li.errors)
		d.Validation = "untrusted"
		d.Warnings = append(d.Warnings, trustErr)
		return li, d
	}

	data, readErr := readConfigFile(canonicalPath)
	if readErr != nil {
		li := LayerIntent{Source: Organization, Path: path, errors: []error{fmt.Errorf("read organization config %q: %w", path, readErr)}}
		return li, inspectManagedConfig(path, readErr, nil, Organization, li.errors)
	}
	li, err := readLayerIntent(path, canonicalPath, data, organizationLayer, nil)
	li.rootRead = true
	if err != nil {
		li.errors = []error{err}
	}
	probe := li.probeConfig()
	if len(li.errors) > 0 {
		probe = nil
	}
	return li, inspectManagedConfig(path, nil, probe, li.Source, li.errors)
}

func deployedLayerEvidence(li LayerIntent, source Source, opts LoadEffectiveOptions) (*lockfile.Document, []ConfigRead, []error) {
	overlays := opts.FileOverlays
	if source == Organization {
		overlays = nil
	}
	if !li.Present() || len(li.errors) > 0 {
		return nil, nil, nil
	}

	var doc *lockfile.Document
	var read *ConfigRead
	if li.NeedsMarketplaceLock() {
		var err error
		doc, read, err = readDeployedLock(li.Path, lockfile.Scope(li.Source.LockScope()), overlays)
		if err != nil {
			return nil, nil, []error{err}
		}
	}
	var reads []ConfigRead
	if read != nil {
		reads = []ConfigRead{*read}
	}
	return doc, reads, nil
}

func ReadIntent(ctx context.Context, opts LoadEffectiveOptions) Intent {
	if err := ctx.Err(); err != nil {
		return Intent{Errors: []error{err}, aborted: true}
	}

	slog.Info("loading effective config")

	repoRoot := opts.RepoRoot
	if repoRoot == "" {
		return Intent{Errors: []error{errors.New("repository root is required: pass a validated workspace repository root")}, aborted: true}
	}
	localDir := opts.LocalConfigDir
	if localDir == "" {
		localDir = repoRoot
	}

	intent := Intent{}

	orgPath := organizationConfigPath(opts.OrganizationPath)
	intent.Layers[Organization], intent.Diagnostics = readOrganizationIntent(orgPath)
	intent.Warnings = append(intent.Warnings, intent.Diagnostics.Warnings...)
	LogManagedDiagnostics(intent.Diagnostics)

	userPath := opts.GlobalPath
	if userPath == "" {
		var err error
		userPath, err = globalConfigPath()
		if err != nil {
			intent.Layers[UserPersonal] = LayerIntent{Source: UserPersonal, errors: []error{err}}
			userPath = ""
		}
	}
	if userPath != "" {
		intent.Layers[UserPersonal] = loadLayerIntent(UserPersonal, userPath, userLayer, opts.FileOverlays)
	}

	repoPath := opts.RepoPath
	if repoPath == "" {
		repoPath = ProjectConfigPath(repoRoot)
	}
	if IsHomeDir(repoRoot) {
		intent.Layers[RepoCommitted] = LayerIntent{Source: RepoCommitted, Path: repoPath}
	} else {
		intent.Layers[RepoCommitted] = loadLayerIntent(RepoCommitted, repoPath, repoLayer, opts.FileOverlays)
	}

	localPath := opts.LocalPath
	if localPath == "" {
		localPath = LocalConfigPath(localDir)
	}
	if IsHomeDir(localDir) {
		intent.Layers[RepoPersonal] = LayerIntent{Source: RepoPersonal, Path: localPath}
	} else {
		intent.Layers[RepoPersonal] = loadLayerIntent(RepoPersonal, localPath, localLayer, opts.FileOverlays)
	}

	validateEnabledPlaceIntent(&intent)
	for _, source := range intentLayerOrder {
		intent.Errors = append(intent.Errors, intent.Layers[source].errors...)
		intent.Warnings = append(intent.Warnings, intent.Layers[source].warnings...)
	}
	return intent
}

func validateEnabledPlaceIntent(intent *Intent) {
	if intent == nil {
		return
	}
	knownProfiles := make(map[string]struct{})
	directProfiles := make(map[string]struct{})
	admittedProfiles := make(map[string]struct{})
	allowed := intent.AllowedMarketplaces()
	machineLayers := []Source{Organization, UserPersonal}
	for _, source := range machineLayers {
		layer := &intent.Layers[source]
		if layer.Source != source || !layer.Present() || layer.Err() != nil {
			continue
		}
		for _, marketplace := range layer.MarketplaceSources() {
			var profileIDs []string
			for _, request := range marketplace.Requests {
				if request.Kind != nameutil.TargetProfileKind {
					continue
				}
				knownProfiles[request.Name] = struct{}{}
				profileIDs = append(profileIDs, request.Name)
			}
			if len(profileIDs) == 0 ||
				ValidateMarketplaceURLs([]MarketplaceEntry{{URL: marketplace.URL, Source: source}}, allowed) != nil {
				continue
			}
			for _, targetID := range profileIDs {
				admittedProfiles[targetID] = struct{}{}
			}
		}
		for _, declaration := range layer.Sources() {
			if declaration.Kind == V4SourceMarketplace {
				continue
			}
			for _, request := range declaration.PlaceRequests {
				if request.Kind == nameutil.TargetProfileKind {
					directProfiles[request.Name] = struct{}{}
					admittedProfiles[request.Name] = struct{}{}
					continue
				}
				targetID, _, scoped := nameutil.SplitPlaceKind(request.Kind)
				if scoped {
					directProfiles[targetID] = struct{}{}
					if _, _, err := targetprofile.BuiltinProfile(targetID); err == nil {
						admittedProfiles[targetID] = struct{}{}
					}
				}
			}
		}
	}
	for _, source := range machineLayers {
		layer := &intent.Layers[source]
		if layer.Source != source || !layer.Present() || layer.Err() != nil || layer.v4 == nil {
			continue
		}
		for index, targetID := range layer.v4.Harnesses {
			if target.IsValid(targetID) {
				continue
			}
			if _, admitted := admittedProfiles[targetID]; admitted {
				continue
			}
			code := "v4.harness"
			reason := "has no declared machine-scope Marketplace target-profile request"
			if _, known := knownProfiles[targetID]; known {
				code = "marketplace.profile.selection-invalid"
				reason = "has no Marketplace target-profile request admitted by allowed_marketplaces"
			} else if _, direct := directProfiles[targetID]; direct {
				code = "marketplace.profile.selection-invalid"
				reason = "has no direct target-profile candidate admitted by source policy"
			}
			path := fmt.Sprintf("%s[%d]", targetListKey(layer.v4.Targets), index)
			err := v4err(code, path, 0, "target %q %s", targetID, reason)
			attachV4ValidationContext(err, layer.Path, layerForIntentSource(source))
			layer.errors = append(layer.errors, err)
		}
	}
}

func bindLayerResult(li LayerIntent, ev Evidence, source Source, allowAbsentOrgMarketplaceLock bool, skipped []MarketplaceSelectionToSkip) LayerResult {
	lr := LayerResult{Source: li.Source, Path: li.Path, Reads: li.Reads, Sources: li.Sources()}
	lr.Errors = append(lr.Errors, li.errors...)
	lr.Errors = append(lr.Errors, ev.errors[source]...)
	lr.Reads = append(lr.Reads, ev.reads[source]...)
	if li.Present() && len(li.errors) == 0 && len(ev.errors[source]) == 0 {
		var (
			cfg *Config
			err error
		)
		if allowAbsentOrgMarketplaceLock && source == Organization && ev.Locks[source] == nil && !li.hasMarketplacePlaceRequests() {
			cfg, err = li.bindAllowAbsentMarketplaceLock(ev.Locks[source])
		} else {
			cfg, err = li.bindWithMarketplaceSelectionSkips(ev.Locks[source], skipped)
		}
		if err != nil {
			lr.Errors = append(lr.Errors, err)
		} else if source == RepoPersonal {
			lr.Local = configAsLocal(cfg)
		} else {
			lr.Config = cfg
		}
	}
	return lr
}

func bindLayers(intent Intent, ev Evidence) EffectiveConfig {
	return bindLayersWithOptions(intent, ev, false, nil)
}

func bindLayersWithOptions(intent Intent, ev Evidence, allowAbsentOrgMarketplaceLock bool, skipped []MarketplaceSelectionToSkip) EffectiveConfig {
	ec := EffectiveConfig{Diagnostics: intent.Diagnostics}
	ec.Errors = intent.Errors[:len(intent.Errors):len(intent.Errors)]
	ec.Warnings = intent.Warnings[:len(intent.Warnings):len(intent.Warnings)]

	ec.Organization = bindLayerResult(intent.Layers[Organization], ev, Organization, allowAbsentOrgMarketplaceLock, skipped)
	ec.User = bindLayerResult(intent.Layers[UserPersonal], ev, UserPersonal, false, skipped)
	ec.Repo = bindLayerResult(intent.Layers[RepoCommitted], ev, RepoCommitted, false, skipped)
	ec.LocalLayer = bindLayerResult(intent.Layers[RepoPersonal], ev, RepoPersonal, false, skipped)
	ec.Local = ec.LocalLayer.Local
	return ec
}

func finishBind(intent Intent, ev Evidence, ec EffectiveConfig) EffectiveConfig {
	if intent.aborted {
		return ec
	}
	ec.Errors = nil
	for _, layer := range ec.LayerResults() {
		ec.Errors = append(ec.Errors, layer.Errors...)
		for _, err := range layer.Errors {
			var validation *V4ValidationError
			if errors.As(err, &validation) &&
				(validation.authoredConfig ||
					(validation.Code != v4MarketplaceLockRequiredCode && validation.Code != v4MarketplaceLockMismatchCode)) {
				ec.ConfigurationValidationFailed = true
			}
		}
	}
	bindingErrorCount := len(ec.Errors)

	if len(intent.Layers[Organization].errors) == 0 && len(ec.Organization.Errors) > 0 {
		var trustErr *OrganizationTrustError
		if errors.As(errors.Join(ev.errors[Organization]...), &trustErr) {
			ec.Diagnostics.State = ManagedInstallationUnmanaged
			ec.Diagnostics.Validation = "blocked"
			ec.Diagnostics.Warnings = append(ec.Diagnostics.Warnings, trustErr)
			ec.Warnings = append(ec.Warnings, trustErr)
		} else {
			ec.Diagnostics.State = ManagedInstallationUnmanaged
			ec.Diagnostics.Validation = "invalid"
		}
	}
	ec.Managed = ec.Diagnostics.Managed()

	for _, err := range ec.Errors {
		slog.Error("effective config layer error", "error", err)
	}

	// Resolve the target harness set. Project-level harnesses take precedence
	// for project operations; user-personal harnesses apply when the project
	// does not specify its own, and organization harnesses remain the fallback.
	if ec.Repo.Config != nil && len(ec.Repo.Config.Harnesses) > 0 {
		ec.TargetHarnesses = append([]string(nil), ec.Repo.Config.Harnesses...)
		ec.TargetHarnessSource = RepoCommitted
	} else if ec.User.Config != nil && (ec.User.Config.HasTargets || len(ec.User.Config.Harnesses) > 0) {
		ec.TargetHarnesses = append([]string(nil), ec.User.Config.Harnesses...)
		ec.TargetHarnessSource = UserPersonal
	} else if ec.Organization.Config != nil &&
		(len(ec.Organization.Config.Harnesses) > 0 || len(ec.Organization.Config.PlaceTargets) > 0) {
		ec.TargetHarnesses = append([]string(nil), ec.Organization.Config.Harnesses...)
		ec.TargetHarnessSource = ec.Organization.Source
	}
	if ec.User.Config != nil &&
		(len(ec.User.Config.Harnesses) > 0 || len(ec.User.Config.PlaceTargets) > 0 || ec.User.Config.HasTargets) {
		ec.PlaceTargets = append([]string(nil), ec.User.Config.PlaceTargets...)
	} else if ec.Organization.Config != nil {
		ec.PlaceTargets = append([]string(nil), ec.Organization.Config.PlaceTargets...)
	}

	slog.Info("resolved target harness set",
		"harnesses", ec.TargetHarnesses,
		"source", ec.TargetHarnessSource,
	)

	layers := make([]Layer, 0, 4)
	if ec.Organization.Config != nil {
		layers = append(layers, Layer{Source: Organization, Config: ec.Organization.Config})
	}
	if ec.User.Config != nil {
		layers = append(layers, Layer{Source: UserPersonal, Config: ec.User.Config})
	}
	if ec.Repo.Config != nil {
		layers = append(layers, Layer{Source: RepoCommitted, Config: ec.Repo.Config})
	}
	if l := LocalConfigAsLayer(ec.Local); l != nil {
		layers = append(layers, *l)
	}

	merged := MergeLayers(layers)
	ec.Merged = merged

	// Resolve the allowlist from the merged file layers. A nil pointer means
	// no layer declared an allowlist, which permits all remote origins. A
	// non-nil empty slice means an explicit empty allowlist, which denies all
	// remote origins.
	var allowed []string
	if merged.AllowedRegistries != nil {
		allowed = *merged.AllowedRegistries
	}
	ec.Allowed = allowed

	if err := ValidateRegistryURLs(merged.Registries, allowed); err != nil {
		slog.Error("registry allowlist rejected one or more URLs", "error", err)
		ec.Errors = append(ec.Errors, err)
	}

	var allowedMarketplaces []string
	if merged.AllowedMarketplaces != nil {
		allowedMarketplaces = *merged.AllowedMarketplaces
	}
	ec.AllowedMarketplaces = allowedMarketplaces

	if err := ValidateMarketplaceURLs(merged.Marketplaces, allowedMarketplaces); err != nil {
		slog.Error("marketplace allowlist rejected one or more URLs", "error", err)
		ec.Errors = append(ec.Errors, err)
	}
	if errs := validateBoundMarketplaceEntries(merged.Marketplaces); len(errs) > 0 {
		err := errors.Join(errs...)
		slog.Error("effective Marketplace entries rejected", "error", err)
		ec.Errors = append(ec.Errors, err)
	}
	if len(ec.Errors) == 0 {
		selected, err := merged.SelectedMarketplaceProfiles()
		if err != nil {
			ec.Errors = append(ec.Errors, err)
		} else if len(ec.PlaceTargets) > 0 {
			for _, targetID := range ec.PlaceTargets {
				if _, ok := selected[targetID]; !ok && !merged.HasDirectPlaceCandidate(targetID) {
					ec.Errors = append(ec.Errors, fmt.Errorf(
						"marketplace.profile.selection-invalid: enabled target %q has no selected profile",
						targetID,
					))
				}
			}
		}
	}
	ec.ConfigurationValidationFailed = ec.ConfigurationValidationFailed || len(ec.Errors) > bindingErrorCount

	if len(ec.Errors) > 0 {
		slog.Error("effective config loaded with errors",
			"error_count", len(ec.Errors),
			"warning_count", len(ec.Warnings),
		)
	} else {
		slog.Info("effective config loaded successfully",
			"registry_count", len(merged.Registries),
			"warning_count", len(ec.Warnings),
		)
	}

	return ec
}

func validateBoundMarketplaceEntries(entries []MarketplaceEntry) []error {
	var acquired []MarketplaceEntry
	var errs []error
	aliases := make(map[string]int, len(entries))
	for i, entry := range entries {
		unacquired := entry.InstanceID == "" && len(entry.Resources) == 0
		if !unacquired {
			acquired = append(acquired, entry)
		}
		if entry.Alias == "" {
			continue
		}
		if j, exists := aliases[entry.Alias]; exists {
			other := entries[j]
			// A parsed registration has no acquired identity yet, but cannot
			// redirect a configured alias to another endpoint.
			if (unacquired || other.InstanceID == "" && len(other.Resources) == 0) && (entry.URL != other.URL || entry.Source == SourceUnset || other.Source == SourceUnset) {
				errs = append(errs, fmt.Errorf("marketplaces[%d].alias %q duplicates marketplaces[%d].alias", i, entry.Alias, j))
			}
		} else {
			aliases[entry.Alias] = i
		}
	}
	return append(errs, ValidateMarketplaceEntries(acquired)...)
}

func Bind(intent Intent, ev Evidence) EffectiveConfig {
	return finishBind(intent, ev, bindLayers(intent, ev))
}

// BindDeployedPlace binds intent against deployed lock evidence for offline
// target-profile inspection and place-target operations. When the organization
// layer intentionally deploys no acquisition lock and none of its Marketplace
// sources request target profiles or place packages, organization policy,
// targets, allowlists, and non-Marketplace sources are still bound while its
// non-place Marketplace resources remain unacquired.
func BindDeployedPlace(intent Intent, ev Evidence) EffectiveConfig {
	return finishBind(intent, ev, bindLayersWithOptions(intent, ev, true, nil))
}

func BindWithMarketplaceSelectionSkips(intent Intent, ev Evidence, skipped []MarketplaceSelectionToSkip) EffectiveConfig {
	return finishBind(intent, ev, bindLayersWithOptions(intent, ev, false, skipped))
}
