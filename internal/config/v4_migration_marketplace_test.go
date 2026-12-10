package config

import (
	"errors"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"os"
	"path/filepath"
	"testing"
)

func assertFileMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected %s absent: %v", path, err)
	}
}

// spec: config-layering/v4-roots-declare-marketplace-sources-and-resources
func TestV4MarketplaceAuthoredSettingsAndAcquisitionEvidence(t *testing.T) {
	fixture := newV4OnlyFixture(t)
	path := fixture.paths[UserPersonal]
	v4OnlyWriteFixture(t, path, v4MarketplaceConfigYAML+"allowed_marketplaces: ['^https://market\\.example$']\nharnesses: [factory]\n")
	intent := ReadIntent(t.Context(), LoadEffectiveOptions{RepoRoot: fixture.repo})
	if len(intent.Errors) != 0 {
		t.Fatal(errors.Join(intent.Errors...))
	}
	layer := intent.Layers[UserPersonal]
	if !layer.NeedsMarketplaceLock() || len(layer.MarketplaceSources()) != 1 || len(layer.MarketplaceSources()[0].Requests) != 2 || layer.Settings().AllowedMarketplaces == nil {
		t.Fatalf("authored selections/policy lost: %#v", layer)
	}
	lockPath := filepath.Join(filepath.Dir(path), "lock.yaml")
	assertFileMissing(t, lockPath)
	if _, err := LoadConfigFromPath(path); !MissingMarketplaceEvidence(err) {
		t.Fatalf("acquired resources missing lock not refused: %v", err)
	}
	doc := v4LockFixture(t, lockfile.ScopeUser)
	data, err := lockfile.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	before := v4OnlyWriteFixture(t, lockPath, string(data))
	cfg, err := LoadConfigFromPath(path)
	if err != nil || len(cfg.Marketplaces) != 1 || len(cfg.Marketplaces[0].Resources) != 4 || cfg.Marketplaces[0].InstanceID != "market-id" {
		t.Fatalf("lock hydration = %#v %v", cfg, err)
	}
	if err := SetHarnessesInConfig(path, []string{"claude"}); err != nil {
		t.Fatal(err)
	}
	v4OnlyAssertUnchanged(t, lockPath, before)
	cfg, err = LoadConfigFromPath(path)
	if err != nil || !equalStrings(cfg.Harnesses, []string{"claude"}) {
		t.Fatalf("harness update failed: %#v %v", cfg, err)
	}
}
