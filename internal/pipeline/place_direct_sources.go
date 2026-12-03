package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"path"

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
	profileRelativePath := path.Join("profiles", targetID+".yaml")
	profilePath := path.Join(entry.Path, profileRelativePath)
	var raw []byte
	var sourceID string
	err := withDirectSourceRoot(ctx, entry, evidence, func(root *fsboundary.Dir) error {
		var err error
		raw, _, err = root.ReadFile(profileRelativePath, targetprofile.MaxProfileBytes)
		return err
	})
	if err != nil {
		return targetprofile.Identity{}, nil, fmt.Errorf("target %s direct profile read: %w", targetID, err)
	}
	if entry.V4Kind == config.V4SourceDirectory {
		root, err := fsboundary.OpenDir(entry.URL)
		if err != nil {
			return targetprofile.Identity{}, nil, err
		}
		sourceID, err = targetprofile.DirectoryProfileSourceID(root.Path())
		closeErr := root.Close()
		if err != nil || closeErr != nil {
			return targetprofile.Identity{}, nil, errors.Join(err, closeErr)
		}
	} else {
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
			if identity == (targetprofile.Identity{}) {
				continue
			}
			slog.Debug("resolving direct target package", "target", targetID, "kind", request.Kind, "name", request.Name, "source_kind", entry.V4Kind)
			var loaded targetprofile.LoadedPackage
			err := withDirectSourceRoot(ctx, entry, evidence, func(root *fsboundary.Dir) error {
				var err error
				loaded, err = targetprofile.LoadPackage(
					root, request.Kind, request.Name, profile, identity,
					targetprofile.PackageLimits{FileCount: 64, FileBytes: 1 << 20, TotalBytes: 4 << 20},
				)
				return err
			})
			if err != nil {
				return nil, fmt.Errorf("load direct place package %s/%s: %w", request.Kind, request.Name, err)
			}
			requirements, err := targetprofile.ParsePackageRequirements(request.Kind, request.Name, loaded.Metadata.Requires)
			if err != nil {
				return nil, err
			}
			sourceID, err := directPlaceSourceID(entry)
			if err != nil {
				return nil, err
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

func directPlaceSourceID(entry config.RegistryEntry) (string, error) {
	if entry.V4Kind == config.V4SourceDirectory {
		root, err := fsboundary.OpenDir(entry.URL)
		if err != nil {
			return "", err
		}
		defer func() { _ = root.Close() }()
		return targetprofile.DirectoryProfileSourceID(root.Path())
	}
	origin, err := gitidentity.CanonicalV1(entry.URL)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("git:%s@%s#%s", origin, entry.Ref, entry.Path), nil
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
			root = scoped
		}
		return consume(root)
	})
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
