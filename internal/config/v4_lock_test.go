package config

import (
	"errors"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func v4sha(letter string) string { return "sha256:" + strings.Repeat(letter, 64) }

func v4LockResource(registryName, registryID, kind, name, revision, content string) lockfile.MarketplaceResourceLock {
	return lockfile.MarketplaceResourceLock{
		RegistryName: registryName, RegistryID: registryID, Kind: kind, Name: name,
		Revision: revision, ContentDigest: lockfile.Digest(content),
		Acquisition: lockfile.MarketplaceAcquisitionMirror,
	}
}

// v4LockFixture builds a normalized v2 lock with two registry bindings, a
// directly requested collection, a derived mirror leaf, a derived index-only
// leaf, and a direct-and-derived artifact.
func v4LockFixture(t *testing.T, scope lockfile.Scope) lockfile.Document {
	t.Helper()
	onboarding := v4LockResource("main", "collections-id", "collection", "onboarding", v4sha("c"), v4sha("c"))
	onboarding.CollectionManifestDigest = lockfile.Digest(v4sha("c"))
	review := v4LockResource("tools", "tools-id", "skill", "review", v4sha("a"), v4sha("a"))
	review.ArchiveDigest = lockfile.Digest(v4sha("b"))
	review.SelectedBy = []lockfile.MarketplaceSelectionLock{
		{RegistryID: "collections-id", Name: "onboarding", Revision: lockfile.Digest(v4sha("c"))},
	}
	leaf := v4LockResource("tools-alias", "tools-id", "skill", "leaf", v4sha("e"), v4sha("e"))
	leaf.ArchiveDigest = lockfile.Digest(v4sha("f"))
	leaf.SelectedBy = []lockfile.MarketplaceSelectionLock{
		{RegistryID: "collections-id", Name: "onboarding", Revision: lockfile.Digest(v4sha("c"))},
	}
	idx := v4LockResource("tools", "tools-id", "skill", "idx", v4sha("7"), v4sha("7"))
	idx.ArchiveDigest = lockfile.Digest(v4sha("8"))
	idx.Acquisition = lockfile.MarketplaceAcquisitionIndexOnly
	idx.RegistryCommit = strings.Repeat("9", 40)
	idx.RegistryManifestDigest = lockfile.Digest(v4sha("6"))
	idx.SourcePath = "skills/idx"
	idx.SelectedBy = []lockfile.MarketplaceSelectionLock{
		{RegistryID: "collections-id", Name: "onboarding", Revision: lockfile.Digest(v4sha("c"))},
	}
	doc, err := lockfile.Normalize(lockfile.Document{
		APIVersion: lockfile.APIVersionV2,
		Scope:      scope,
		Marketplaces: []lockfile.MarketplaceLock{{
			URL:        "https://market.example",
			InstanceID: "market-id",
			RegistryBindings: []lockfile.MarketplaceRegistryBinding{
				{Name: "main", RegistryID: "collections-id"},
				{Name: "tools", RegistryID: "tools-id"},
				{Name: "tools-alias", RegistryID: "tools-id"},
			},
			Resources: []lockfile.MarketplaceResourceLock{onboarding, review, leaf, idx},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

const v4MarketplaceConfigYAML = `apiVersion: agent-marketplace/v4
sources: {m: {marketplace: https://MARKET.example/}}
resources:
  m:
    include:
      - tools/skill/review: {as: local-review, revision: sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa}
      - main/collection/onboarding
`

// spec: deployed-acquisition-locks/wrong-scope-in-single-file-read
func TestLoadV4MarketplaceConfigWrongScopeLockRejectedAtRead(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scope lockfile.Scope
		want  string
	}{
		{name: "matching scope binds evidence", scope: lockfile.ScopeRepo},
		{name: "wrong scope rejected before bind", scope: lockfile.ScopeUser, want: "v4.marketplace-lock-mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			configPath := filepath.Join(dir, "config.yaml")
			if err := os.WriteFile(configPath, []byte(v4MarketplaceConfigYAML), 0o600); err != nil {
				t.Fatal(err)
			}
			data, err := lockfile.Encode(v4LockFixture(t, tc.scope))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "lock.yaml"), data, 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := LoadConfigFromPath(configPath)
			if tc.want == "" {
				if err != nil || cfg == nil || len(cfg.Marketplaces) != 1 {
					t.Fatalf("control load = %#v, err = %v", cfg, err)
					return
				}
				return
			}
			var validation *V4ValidationError
			if !errors.As(err, &validation) || validation.Code != tc.want {
				t.Fatalf("error = %v, want V4ValidationError %s rejecting the lock at read", err, tc.want)
			}
		})
	}
}
