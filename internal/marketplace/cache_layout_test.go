package marketplace

import (
	"bytes"
	"context"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mainClientReadArtifact performs the read an older client does on the legacy
// artifact path: a verified entry is decoded and validated as that client validates
// it, and anything else is treated as absent so the client refetches.
func mainClientReadArtifact(cache *Cache, digest string) error {
	raw, verified, err := cache.ReadArtifact(digest)
	if err != nil {
		return err
	}
	if raw == nil || !verified {
		return nil
	}
	ca, caRaw, err := hccartifact.Decode(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	if err := ca.ValidateArchive(nil); err != nil {
		return err
	}
	return ca.VerifyArchiveDigest(caRaw)
}

// spec: marketplace-api/placeholder-form-archives-stay-out-of-the-legacy-artifact-path
func TestPlaceholderBytesAtLegacyPathBreakOlderReaders(t *testing.T) {
	raw, placeholder, manifest := readToolchainFixture(t, currentToolchain())
	_ = raw
	cache := NewCache(t.TempDir())
	if _, err := cache.WriteArtifact(manifest.ArchiveDigest, placeholder); err != nil {
		t.Fatal(err)
	}
	if err := cache.MarkArtifactVerified(manifest.ArchiveDigest); err != nil {
		t.Fatal(err)
	}
	err := mainClientReadArtifact(cache, manifest.ArchiveDigest)
	if err == nil || !strings.Contains(err.Error(), "archive digest mismatch") {
		t.Fatalf("older client read of placeholder bytes at the legacy path = %v, want an archive digest mismatch", err)
	}
}

// spec: marketplace-api/cached-placeholder-form-archive-serves-offline-resolution
func TestCachedNoFetchResolvesPlaceholderFormFromCache(t *testing.T) {
	for _, goMajorMinor := range toolchainFixtureVersions {
		t.Run("recorded-by-"+goMajorMinor, func(t *testing.T) {
			raw, placeholder, manifest := readToolchainFixture(t, goMajorMinor)
			server := serveToolchainFixtureResource(t, raw, placeholder, manifest, true)
			cfg := toolchainFixtureConfig(server.URL, manifest)
			cache := NewCache(t.TempDir())
			if _, errs := (&Resolver{Cache: cache}).Resolve(context.Background(), cfg, []hcc.Target{hcc.TargetClaude}, resolver.MarketplaceResolveModeRefresh); len(errs) != 0 {
				t.Fatalf("online resolve: %v", errs)
			}

			server.Close()
			resolved, errs := (&Resolver{Cache: cache}).Resolve(context.Background(), cfg, []hcc.Target{hcc.TargetClaude}, resolver.MarketplaceResolveModeCachedNoFetch)
			if len(errs) != 0 || len(resolved) != 1 {
				t.Fatalf("offline resolve from placeholder location: artifacts=%d errors=%v", len(resolved), errs)
			}
			if resolved[0].MarketplaceArchiveDigest != manifest.ArchiveDigest {
				t.Fatalf("offline archive digest %q, want %q", resolved[0].MarketplaceArchiveDigest, manifest.ArchiveDigest)
			}
		})
	}
}

// spec: marketplace-api/placeholder-form-archive-is-collected-with-its-archive
func TestCacheGarbageCollectRejectsSymlinkedPlaceholderEntry(t *testing.T) {
	c := NewCache(t.TempDir())
	external := t.TempDir()
	digest := "sha256:" + strings.Repeat("4", 64)
	if err := os.MkdirAll(filepath.Join(c.root, placeholderArchivesDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(external, "artifact.tar.gz"), []byte("external"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(c.root, placeholderArchivesDirName, safeDigest(digest))); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GarbageCollect(false, GCRoots{}); err == nil {
		t.Fatal("symlinked placeholder entry did not fail closed")
	}
	if _, err := os.Stat(filepath.Join(external, "artifact.tar.gz")); err != nil {
		t.Fatalf("symlink target was removed: %v", err)
	}
}
