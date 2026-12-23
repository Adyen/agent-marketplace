package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"slices"
	"sort"

	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/gitidentity"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

func deployedPlaceProfileSelector(
	intent config.Intent,
	evidence config.Evidence,
	cfg *config.Config,
	profileCache *marketplace.Cache,
) PlaceProfileSelector {
	readLocked := deployedPlaceProfileReader(intent, evidence, cfg, profileCache)
	return func(ctx context.Context, targetID string, mode resolver.MarketplaceResolveMode) (targetprofile.Identity, []byte, error) {
		selected, err := cfg.SelectedMarketplaceProfiles()
		if err != nil {
			return targetprofile.Identity{}, nil, err
		}
		var identities []targetprofile.Identity
		var profiles [][]byte
		nativeSelected := false
		if identity, ok := selected[targetID]; ok {
			raw, err := readLocked(ctx, identity, mode)
			if err != nil {
				return targetprofile.Identity{}, nil, err
			}
			identities = append(identities, identity)
			profiles = append(profiles, raw)
		}
		for _, entry := range cfg.Registries {
			if entry.Source != config.Organization && entry.Source != config.UserPersonal {
				continue
			}
			nativeSelected = nativeSelected || entry.SourceAdapter == targetID
			for _, request := range entry.V4PlaceRequests {
				if request.Kind != nameutil.TargetProfileKind || request.Name != targetID {
					continue
				}
				identity, raw, err := readDirectPlaceProfile(ctx, entry, evidence, targetID)
				if err != nil {
					return targetprofile.Identity{}, nil, err
				}
				identities = append(identities, identity)
				profiles = append(profiles, raw)
			}
		}
		if len(identities) == 0 {
			if nativeSelected {
				raw, identity, err := targetprofile.BuiltinProfile(targetID)
				return identity, raw, err
			}
			return targetprofile.Identity{}, nil, fmt.Errorf("marketplace.profile.selection-invalid: target %s has no selected profile", targetID)
		}
		for i := 1; i < len(identities); i++ {
			if identities[i] != identities[0] {
				return targetprofile.Identity{}, nil, fmt.Errorf(
					"marketplace.profile.selection-ambiguous: target %s selects %s and %s",
					targetID, identities[0].SourceID, identities[i].SourceID,
				)
			}
		}
		return identities[0], profiles[0], nil
	}
}

func readSelectedPlaceProfile(
	ctx context.Context,
	cfg *config.Config,
	selectProfile PlaceProfileSelector,
	readProfile PlaceProfileReader,
	targetID string,
	mode resolver.MarketplaceResolveMode,
) (targetprofile.Identity, []byte, error) {
	if selectProfile != nil {
		return selectProfile(ctx, targetID, mode)
	}
	selected, err := cfg.SelectedMarketplaceProfiles()
	if err != nil {
		return targetprofile.Identity{}, nil, err
	}
	identity, ok := selected[targetID]
	if !ok {
		raw, identity, err := targetprofile.BuiltinProfile(targetID)
		return identity, raw, err
	}
	if readProfile == nil {
		return targetprofile.Identity{}, nil, fmt.Errorf("deployed profile reader is unavailable")
	}
	raw, err := readProfile(ctx, identity, mode)
	return identity, raw, err
}

func readDirectPlaceProfile(
	ctx context.Context,
	entry config.RegistryEntry,
	evidence config.Evidence,
	targetID string,
) (targetprofile.Identity, []byte, error) {
	if !entry.Source.IsMachineScope() {
		return targetprofile.Identity{}, nil, fmt.Errorf("marketplace.profile.invalid-scope: direct profile %s is not machine-scoped", targetID)
	}
	profileRelativePath := path.Join("adapters", targetID+".yaml")
	profilePath := path.Join(entry.Path, profileRelativePath)
	var raw []byte
	var sourceID string
	err := withDirectSourceRoot(ctx, entry, evidence, func(root *fsboundary.Dir) error {
		var err error
		raw, _, err = root.ReadFile(profileRelativePath, targetprofile.MaxProfileBytes)
		if err == nil && entry.V4Kind == config.V4SourceDirectory {
			sourceID, err = targetprofile.DirectoryProfileSourceID(root.Path())
		}
		return err
	})
	if err != nil {
		return targetprofile.Identity{}, nil, fmt.Errorf("target %s direct profile read: %w", targetID, err)
	}
	if entry.V4Kind == config.V4SourceGit {
		origin, err := gitidentity.CanonicalV1(entry.URL)
		if err != nil {
			return targetprofile.Identity{}, nil, err
		}
		sourceID, err = targetprofile.GitProfileSourceID(origin, entry.Ref, profilePath)
		if err != nil {
			return targetprofile.Identity{}, nil, err
		}
	}
	digest := sha256.Sum256(raw)
	identity := targetprofile.Identity{
		TargetID: targetID, SourceID: sourceID,
		RevisionDigest: "sha256:" + hex.EncodeToString(digest[:]),
	}
	if _, err := targetprofile.Parse(raw, identity); err != nil {
		return targetprofile.Identity{}, nil, fmt.Errorf("target %s profile validation: %w", targetID, err)
	}
	return identity, raw, nil
}

func resolveDirectPlacePackages(
	ctx context.Context,
	cfg *config.Config,
	evidence config.Evidence,
	approvedProfiles map[targetprofile.Identity][]byte,
) ([]marketplace.ResolvedPlacePackage, error) {
	var resolved []marketplace.ResolvedPlacePackage
	for _, entry := range cfg.Registries {
		if entry.Source != config.Organization && entry.Source != config.UserPersonal {
			continue
		}
		if entry.SourceAdapter != "" {
			native, err := resolveNativeDirectPlace(ctx, entry, cfg.Registries, evidence, approvedProfiles)
			if err != nil {
				return nil, err
			}
			resolved = append(resolved, native...)
			continue
		}
		for _, request := range entry.V4PlaceRequests {
			targetID, _, scoped := nameutil.SplitPlaceKind(request.Kind)
			if !scoped {
				continue
			}
			var identity targetprofile.Identity
			var profile []byte
			for candidate, raw := range approvedProfiles {
				if candidate.TargetID == targetID {
					identity, profile = candidate, raw
					break
				}
			}
			if identity == (targetprofile.Identity{}) || resolver.DirectPlaceRequestExcluded(entry, request, cfg.Registries) {
				continue
			}
			slog.Debug("resolving direct target package", "target", targetID, "kind", request.Kind, "name", request.Name, "source_kind", entry.V4Kind)
			var loaded targetprofile.LoadedPackage
			var sourceID string
			err := withDirectSourceRoot(ctx, entry, evidence, func(root *fsboundary.Dir) error {
				var err error
				loaded, err = targetprofile.LoadPackage(
					root, request.Kind, request.Name, profile, identity,
					targetprofile.PackageLimits{FileCount: 64, FileBytes: 1 << 20, TotalBytes: 4 << 20},
				)
				if err == nil && entry.V4Kind == config.V4SourceDirectory {
					sourceID = targetprofile.DirectoryPackageSourceID(root.Path())
				}
				return err
			})
			if err != nil {
				return nil, fmt.Errorf("load direct place package %s/%s: %w", request.Kind, request.Name, err)
			}
			if loaded.RegistrationID != "" {
				return nil, fmt.Errorf("target.place.direct-register-unsupported: %s/%s requires a hosted Marketplace source",
					nameutil.FormatPlaceKindDisplay(request.Kind), request.Name)
			}
			requirements, err := targetprofile.ParsePackageRequirements(request.Kind, request.Name, loaded.Metadata.Requires)
			if err != nil {
				return nil, err
			}
			if entry.V4Kind == config.V4SourceGit {
				origin, err := gitidentity.CanonicalV1(entry.URL)
				if err != nil {
					return nil, err
				}
				sourceID = fmt.Sprintf("git:%s@%s#%s", origin, entry.Ref, entry.Path)
			}
			resolved = append(resolved, marketplace.ResolvedPlacePackage{
				Direct: &marketplace.DirectPlacePackage{
					SourceID: sourceID, Kind: request.Kind, Name: request.Name, Binding: loaded.Binding,
					Requirements: requirements,
				},
				Files: loaded.Files, ManualSetup: append([]string(nil), loaded.Metadata.ManualSetup...),
			})
		}
	}
	slog.Debug("direct target package resolution complete", "packages", len(resolved))
	return resolved, nil
}

var nativeDirectLimits = targetprofile.PackageLimits{
	FileCount: targetprofile.NativePackageFileLimit, FileBytes: 1 << 20, TotalBytes: 4 << 20,
}

func resolveNativeDirectPlace(ctx context.Context, entry config.RegistryEntry, entries []config.RegistryEntry, evidence config.Evidence, approved map[targetprofile.Identity][]byte) ([]marketplace.ResolvedPlacePackage, error) {
	var wanted []config.V4ResourceRequest
	for _, item := range entry.V4PlaceRequests {
		id, _, scoped := nameutil.SplitPlaceKind(item.Kind)
		if scoped && id == entry.SourceAdapter && !resolver.DirectPlaceRequestExcluded(entry, item, entries) {
			wanted = append(wanted, item)
		}
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	var identity targetprofile.Identity
	var raw []byte
	for candidate, data := range approved {
		if candidate.TargetID == entry.SourceAdapter {
			if raw != nil {
				return nil, fmt.Errorf("multiple approved profiles for source_adapter %s", entry.SourceAdapter)
			}
			identity, raw = candidate, data
		}
	}
	if raw == nil {
		return nil, nil
	}
	var out []marketplace.ResolvedPlacePackage
	err := withDirectSourceRoot(ctx, entry, evidence, func(root *fsboundary.Dir) error {
		packages, err := targetprofile.LoadNativePackages(root, raw, identity, nativeDirectLimits)
		if err != nil {
			return err
		}
		sourceID := targetprofile.DirectoryPackageSourceID(root.Path())
		commit := ""
		if entry.V4Kind == config.V4SourceGit {
			origin, oid, err := directGitCommit(evidence, entry)
			if err != nil {
				return err
			}
			sourceID = fmt.Sprintf("git:%s@%s#%s", origin, entry.Ref, entry.Path)
			commit = oid.String()
		}
		for _, request := range wanted {
			i := slices.IndexFunc(packages, func(pkg targetprofile.NativePackage) bool {
				return pkg.Kind == request.Kind && pkg.Name == request.Name
			})
			if i < 0 {
				return fmt.Errorf("source_adapter %s: native package %s/%s was not found", entry.SourceAdapter, request.Kind, request.Name)
			}
			pkg := packages[i]
			requires, err := targetprofile.ParsePackageRequirements(pkg.Kind, pkg.Name, pkg.Metadata.Requires)
			if err != nil {
				return fmt.Errorf("%s: %w", pkg.Marker, err)
			}
			out = append(out, marketplace.ResolvedPlacePackage{
				Direct: &marketplace.DirectPlacePackage{
					SourceID: sourceID, SourcePath: path.Join(entry.Path, pkg.Marker), SourceCommit: commit,
					Kind: pkg.Kind, Name: pkg.Name, Binding: pkg.Binding, Requirements: requires,
				},
				Files: pkg.Files, ManualSetup: pkg.Metadata.ManualSetup,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func withDirectSourceRoot(
	ctx context.Context,
	entry config.RegistryEntry,
	evidence config.Evidence,
	consume func(*fsboundary.Dir) error,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if entry.V4Kind == config.V4SourceDirectory {
		root, err := fsboundary.OpenDir(entry.URL)
		if err != nil {
			return err
		}
		defer func() { _ = root.Close() }()
		return consume(root)
	}
	if entry.V4Kind != config.V4SourceGit {
		return fmt.Errorf("unsupported direct place source kind %q", entry.V4Kind)
	}
	if !entry.Source.IsMachineScope() {
		return fmt.Errorf("marketplace.profile.invalid-scope: direct Git place source is not machine-scoped")
	}
	origin, commit, err := directGitCommit(evidence, entry)
	if err != nil {
		return err
	}
	configuredRoot, err := cache.NormalizeExactGitRoot(entry.Path)
	if err != nil {
		return err
	}
	return cache.WithExactGitReadOnlyRoot(ctx, origin, commit, configuredRoot, func(snapshot string) error {
		root, err := fsboundary.OpenDir(snapshot)
		if err != nil {
			return err
		}
		defer func() { _ = root.Close() }()
		if entry.Path != "" && entry.Path != "." {
			scoped, err := root.OpenPath(entry.Path)
			if err != nil {
				return err
			}
			defer func() { _ = scoped.Close() }()
			return consume(scoped)
		}
		return consume(root)
	})
}

// AdapterResourceListing is one adapter resource: configured through a v4
// place request or available in a configured direct source tree. Kind is the
// canonical scoped kind (<adapter>/<local-kind>) and Source identifies the
// direct source root it belongs to.
type AdapterResourceListing struct {
	Kind     string
	Name     string
	Source   string
	Selected bool
	// Registry is the configured direct source that owns the resource; nil for
	// Marketplace pins, which carry Marketplace and Pin instead.
	Registry    *config.RegistryEntry
	Marketplace *config.MarketplaceEntry
	Pin         *config.MarketplaceResourcePin
}

// ListAdapterResources lists configured scoped Marketplace pins and direct-source
// requests, plus resources available in configured direct sources.
// It is read-only and never fetches: Git sources open through exact
// deployed lock evidence, and configured rows remain even when a source
// cannot be opened.
func (resolved ResolveResult) ListAdapterResources(ctx context.Context) ([]AdapterResourceListing, error) {
	cfg := resolved.placeConfig
	if cfg == nil {
		return nil, nil
	}
	type key struct {
		kind, name, source string
		ref, path          string
		directKind         config.V4SourceKind
	}
	listings := make(map[key]AdapterResourceListing)
	add := func(entry config.RegistryEntry, kind, name, source string, selected bool) {
		sourceURL := entry.URL
		sourcePath := entry.Path
		if entry.V4Kind == config.V4SourceGit {
			sourceURL = config.NormalizeGitURL(sourceURL)
			sourcePath = config.NormalizeRegistryPath(sourcePath)
		}
		k := key{
			kind: kind, name: name, source: sourceURL, ref: entry.Ref, path: sourcePath, directKind: entry.V4Kind,
		}
		if existing, ok := listings[k]; ok {
			if selected && entry.Source == config.Organization {
				existing.Registry = &entry
			}
			existing.Selected = existing.Selected || selected
			listings[k] = existing
			return
		}
		listings[k] = AdapterResourceListing{Kind: kind, Name: name, Source: source, Selected: selected, Registry: &entry}
	}
	for _, entry := range cfg.Registries {
		if entry.Source != config.Organization && entry.Source != config.UserPersonal {
			continue
		}
		var configured []config.V4ResourceRequest
		var adapterIDs []string
		for _, request := range entry.V4PlaceRequests {
			if _, _, scoped := nameutil.SplitPlaceKind(request.Kind); scoped {
				configured = append(configured, request)
				continue
			}
			if request.Kind == nameutil.TargetProfileKind && nameutil.IsTargetIdentifier(request.Name) {
				adapterIDs = append(adapterIDs, request.Name)
			}
		}
		sourceLabel := entry.URL
		if entry.SourceAdapter != "" {
			identity, raw, err := readSelectedPlaceProfile(ctx, cfg, resolved.placeProfileSelector, resolved.placeProfileReader,
				entry.SourceAdapter, resolver.MarketplaceResolveModeCachedNoFetch)
			if err == nil {
				err = withDirectSourceRoot(ctx, entry, resolved.placeEvidence, func(root *fsboundary.Dir) error {
					sourceLabel = directSourceLabel(entry, root)
					packages, err := targetprofile.LoadNativePackages(root, raw, identity, nativeDirectLimits)
					for _, pkg := range packages {
						add(entry, pkg.Kind, pkg.Name, sourceLabel, false)
					}
					return err
				})
			}
			if err != nil && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			adapterIDs = nil
		}
		if len(adapterIDs) != 0 &&
			(entry.V4Kind == config.V4SourceDirectory || entry.V4Kind == config.V4SourceGit) {
			err := withDirectSourceRoot(ctx, entry, resolved.placeEvidence, func(root *fsboundary.Dir) error {
				sourceLabel = directSourceLabel(entry, root)
				resources, err := root.OpenPath("resources")
				if err != nil {
					if errors.Is(err, fs.ErrNotExist) {
						return nil
					}
					return err
				}
				defer func() { _ = resources.Close() }()
				native, err := resources.NativeRoot()
				if err != nil {
					return err
				}
				defer func() { _ = native.Close() }()
				resourceFS := native.FS()
				for _, adapterID := range adapterIDs {
					kindDirs, err := fs.ReadDir(resourceFS, adapterID)
					if err != nil {
						if errors.Is(err, fs.ErrNotExist) {
							continue
						}
						return err
					}
					for _, kindDir := range kindDirs {
						if !kindDir.IsDir() || !nameutil.IsTargetIdentifier(kindDir.Name()) {
							continue
						}
						kind := adapterID + "/" + kindDir.Name()
						resourceDirs, err := fs.ReadDir(resourceFS, path.Join(adapterID, kindDir.Name()))
						if err != nil {
							if errors.Is(err, fs.ErrNotExist) {
								continue
							}
							return err
						}
						for _, resourceDir := range resourceDirs {
							if resourceDir.IsDir() && nameutil.IsPlacePackageName(resourceDir.Name()) {
								add(entry, kind, resourceDir.Name(), sourceLabel, false)
							}
						}
					}
				}
				return nil
			})
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
			}
		}
		for _, request := range configured {
			add(entry, request.Kind, request.Name, sourceLabel,
				!resolver.DirectPlaceRequestExcluded(entry, request, cfg.Registries))
		}
	}
	for _, entry := range cfg.Marketplaces {
		if entry.Source != config.Organization && entry.Source != config.UserPersonal {
			continue
		}
		for i := range entry.Resources {
			pin := entry.Resources[i]
			if _, _, scoped := nameutil.SplitPlaceKind(pin.Kind); !scoped {
				continue
			}
			if cfg.MarketplacePinExcluded(entry, pin) {
				continue
			}
			entryCopy := entry
			pinCopy := pin
			kind, name, source := pin.Kind, marketplaceInstalledName(pin), entry.URL
			k := key{kind: kind, name: name, source: source}
			if existing, ok := listings[k]; ok {
				existing.Selected = true
				listings[k] = existing
				continue
			}
			listings[k] = AdapterResourceListing{
				Kind: kind, Name: name, Source: source, Selected: true,
				Marketplace: &entryCopy, Pin: &pinCopy,
			}
		}
	}
	ordered := make([]AdapterResourceListing, 0, len(listings))
	for _, listing := range listings {
		ordered = append(ordered, listing)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Kind != ordered[j].Kind {
			return ordered[i].Kind < ordered[j].Kind
		}
		if ordered[i].Name != ordered[j].Name {
			return ordered[i].Name < ordered[j].Name
		}
		if ordered[i].Source != ordered[j].Source {
			return ordered[i].Source < ordered[j].Source
		}
		left, right := ordered[i].Registry, ordered[j].Registry
		if left != nil && right != nil {
			if left.Ref != right.Ref {
				return left.Ref < right.Ref
			}
			if left.Path != right.Path {
				return left.Path < right.Path
			}
			if left.V4Kind != right.V4Kind {
				return left.V4Kind < right.V4Kind
			}
		}
		return false
	})
	return ordered, nil
}

// directSourceLabel identifies a configured direct source for display;
// directory labels need the captured canonical root, Git labels the canonical
// origin, and anything else falls back to the configured URL.
func directSourceLabel(entry config.RegistryEntry, root *fsboundary.Dir) string {
	if entry.V4Kind == config.V4SourceDirectory {
		return targetprofile.DirectoryPackageSourceID(root.Path())
	}
	if origin, err := gitidentity.CanonicalV1(entry.URL); err == nil {
		return fmt.Sprintf("git:%s@%s#%s", origin, entry.Ref, entry.Path)
	}
	return entry.URL
}

func directGitCommit(evidence config.Evidence, entry config.RegistryEntry) (string, cache.GitOID, error) {
	origin, err := gitidentity.CanonicalV1(entry.URL)
	if err != nil {
		return "", cache.GitOID{}, err
	}
	doc := evidence.Locks[entry.Source]
	if doc == nil || doc.APIVersion != lockfile.APIVersionV2 ||
		doc.Scope != lockfile.Scope(entry.Source.LockScope()) {
		return "", cache.GitOID{}, fmt.Errorf("lock.missing: direct Git place source %s@%s has no v2 lock", origin, entry.Ref)
	}
	var found *lockfile.GitRegistry
	for i := range doc.Registries {
		registry := &doc.Registries[i]
		if registry.URL != origin || registry.Ref != entry.Ref {
			continue
		}
		if found != nil && found.Commit != registry.Commit {
			return "", cache.GitOID{}, fmt.Errorf("lock.ambiguous: direct Git place source %s@%s has different commits", origin, entry.Ref)
		}
		found = registry
	}
	if found == nil {
		return "", cache.GitOID{}, fmt.Errorf("lock.missing: direct Git place source %s@%s has no v2 lock record", origin, entry.Ref)
	}
	commit, err := lockfile.ParseGitOID(found.Commit.String())
	return origin, commit, err
}
