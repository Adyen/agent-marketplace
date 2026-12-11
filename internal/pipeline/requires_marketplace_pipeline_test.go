package pipeline

import (
	"context"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setSkillWithRequires(t *testing.T, f *layerMarketplaceServer, registry store.Registry, name string, requires []any) {
	t.Helper()
	skill := ir.NewSkill(name, name+" description", name+" body", []string{"user"}, map[string]any{
		"metadata": map[string]any{"requires": requires},
	}, ir.SourceRef{})
	artifact, err := hccartifact.FromIR(skill)
	if err != nil {
		t.Fatalf("FromIR: %v", err)
	}
	artifact.Manifest.RegistryID = string(registry.ID)
	artifact.Manifest.RegistrySlug = registry.Slug
	artifact.Manifest.Revision = artifact.Manifest.ContentDigest
	raw, archiveDigest, err := hccartifact.Encode(artifact)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	f.resources[registry.Slug+"/skill/"+name] = layerMarketplaceResource{
		kind: "skill", name: name, raw: raw, archiveDigest: archiveDigest,
		revision: layerAssessedRevision(store.ResourceRevision{
			Coordinate:    store.ResourceCoordinate{Marketplace: store.MarketplaceID(f.instanceID), Registry: registry.ID, Kind: "skill", Name: name},
			ContentDigest: store.RevisionDigest(artifact.Manifest.ContentDigest),
			ArchiveDigest: store.ArchiveDigest(archiveDigest),
		}),
	}
}

type requiresHeldScope struct {
	name       string
	source     config.Source
	scope      Scope
	configPath func(home, repo string) string
	lockPath   func(home, repo string) string
}

// requiresHeldFixture installs a parent pin through the layer mutation, then
// adds a lock record for "helper" held only by a requires edge from parent.
// It returns the config and lock paths and the fake server.
func requiresHeldFixture(t *testing.T, expand bool, scope requiresHeldScope) (home, repo, configPath, lockPath string, fake *layerMarketplaceServer) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(t.TempDir(), "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	repo = t.TempDir()
	configPath = scope.configPath(home, repo)
	lockPath = scope.lockPath(home, repo)
	requires := "requires: {expand: false}\n"
	if expand {
		requires = "requires: {expand: true}\n"
	}
	userConfig := filepath.Join(home, ".agents", "config.yaml")
	writeFileMode(t, userConfig, "apiVersion: agent-marketplace/v4\nharnesses: [devin]\n", 0o600)
	writeFileMode(t, configPath, "apiVersion: agent-marketplace/v4\nharnesses: [devin]\n"+requires, 0o600)
	fake = newLayerMarketplaceServer(t)
	registry := fake.addRegistry(t, "source")
	setSkillWithRequires(t, fake, registry, "parent", []any{"skill:helper"})
	fake.addSkill(t, registry, "helper")
	entry := config.MarketplaceEntry{URL: fake.URL, InstanceID: fake.instanceID}
	pins := layerPreparePins(t, fake, "skill", "parent")
	if _, err := MutateMarketplaceLayer(context.Background(), repo, repo, configPath, scope.source, func(m *MarketplaceLayerMutation) error {
		return m.IncludePins(entry, pins)
	}, nil); err != nil {
		t.Fatalf("install parent: %v", err)
	}

	doc := layerMarketplaceLockDoc(t, lockPath)
	parent := marketplaceLockResource(doc, "skill", "parent")
	if parent == nil {
		t.Fatalf("lock missing parent record: %#v", doc.Marketplaces[0].Resources)
		return
	}
	helper := *parent
	helper.Name = "helper"
	helper.SelectedBy = []lockfile.MarketplaceSelectionLock{{
		RegistryID: parent.RegistryID, Kind: "skill", Name: "parent", Revision: parent.ContentDigest,
	}}
	doc.Marketplaces[0].Resources = append(doc.Marketplaces[0].Resources, helper)
	data, err := lockfile.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	writeFileMode(t, lockPath, string(data), 0o644)
	return home, repo, configPath, lockPath, fake
}

var requiresHeldScopes = []requiresHeldScope{
	{name: "user", source: config.UserPersonal, scope: ScopeUser,
		configPath: func(home, repo string) string { return filepath.Join(home, ".agents", "config.yaml") },
		lockPath:   func(home, repo string) string { return filepath.Join(home, ".agents", "lock.yaml") }},
	{name: "repo", source: config.RepoCommitted, scope: ScopeRepo,
		configPath: func(home, repo string) string { return filepath.Join(repo, ".agents", "config.yaml") },
		lockPath:   func(home, repo string) string { return filepath.Join(repo, ".agents", "lock.yaml") }},
}

// spec: resource-removal/enabled-removal-of-a-requires-held-marketplace-prerequisite
// spec: resource-removal/advisory-removal-of-a-requires-held-marketplace-prerequisite
func TestToggleOffRequiresHeldMarketplacePin(t *testing.T) {
	for _, expand := range []bool{true, false} {
		for _, scope := range requiresHeldScopes {
			t.Run(scope.name+"/expand="+fmt.Sprint(expand), func(t *testing.T) {
				_, repo, configPath, lockPath, _ := requiresHeldFixture(t, expand, scope)
				ec := LoadEffective(context.Background(), ConfigLoadStrict, config.LoadEffectiveOptions{RepoRoot: repo, LocalConfigDir: repo}, nil)
				if len(ec.Errors) > 0 {
					t.Fatal(ec.Errors)
				}
				pin, entry, matches := marketplaceRequiresHeldPinMatches(ec.Merged, "helper", ir.KindSkill, true)
				if matches != 1 || !pin.RequiresHeld() {
					t.Fatalf("requires-held prerequisite missing: matches=%d, pin=%#v", matches, pin)
				}
				if _, err := ToggleMarketplacePin(context.Background(), repo, repo, configPath, scope.source, entry, pin, false); err != nil {
					t.Fatalf("toggle off: %v", err)
				}
				raw, err := os.ReadFile(configPath)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(raw), "exclude:") != expand {
					t.Fatalf("exclusion must follow effective expansion policy:\n%s", raw)
				}
				doc := layerMarketplaceLockDoc(t, lockPath)
				if marketplaceLockResource(doc, "skill", "helper") != nil {
					t.Fatal("requires-held prerequisite survived toggle off")
				}
				if marketplaceLockResource(doc, "skill", "parent") == nil || !strings.Contains(string(raw), "source/skill/parent") {
					t.Fatal("toggle off removed the requiring resource")
				}
			})
		}
	}
}
