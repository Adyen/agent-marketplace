package marketplace

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	cachefs "github.com/Adyen/agent-marketplace/internal/cache"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/plugindecode"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/artifact"
)

func stageVerifiedPlugin(cache *Cache, ca hccartifact.CanonicalArtifact) (*ir.Plugin, string, error) {
	payload, err := artifact.VerifiedPluginPayload(ca)
	if err != nil {
		return nil, "", err
	}
	root := cache.MirrorResourceDir(ca.Manifest.ContentDigest)
	decode := func() (*ir.Plugin, error) {
		entry := plugindecode.CatalogEntry{Name: payload.Name, Strict: payload.Strict, Overlay: payload.Overlay}
		plugin, _, err := plugindecode.DecodeEntry(root, "factory-marketplace", entry)
		if err != nil {
			return nil, err
		}
		inventory := artifact.NewPluginPayload(plugin, payload.Strict, payload.Overlay)
		if plugin.HasDependencies() || len(plugin.Invalid) != 0 || inventory.Name != payload.Name ||
			inventory.Version != payload.Version || !slices.Equal(inventory.Members, payload.Members) ||
			!slices.Equal(inventory.Files, payload.Files) {
			return nil, fmt.Errorf("%w: decoded package does not match its hosted inventory", ErrArtifactIdentityMismatch)
		}
		return plugin, nil
	}
	decoded, err := cachefs.WithCacheMutationLock(func() (*ir.Plugin, error) {
		if err := validateCacheDirectory(cache.root, root); err != nil {
			return nil, err
		}
		// Another checkout may still be reading this exact generation.
		if plugin, err := decode(); err == nil {
			return plugin, nil
		}
		if err := os.RemoveAll(root); err != nil {
			return nil, err
		}
		for _, file := range payload.Files {
			dst := filepath.Join(root, filepath.FromSlash(file.Path))
			if err := ensureCacheDirectory(cache.root, filepath.Dir(dst)); err != nil {
				return nil, err
			}
			mode := os.FileMode(0o644)
			if file.Executable {
				mode = 0o755
			}
			if err := writeAtomic(cache.root, dst, artifact.PluginAsset(ca, file.Path), mode, ""); err != nil {
				return nil, err
			}
		}
		return decode()
	})
	return decoded, root, err
}
