package pipeline

import (
	"bytes"
	"context"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/config"
	"os"
	"slices"
	"strings"
	"testing"
)

// spec: resource-removal/disambiguate-marketplace-pins-before-removal
func TestRemoveUndiscoverableMarketplaceSourceAmbiguity(t *testing.T) {
	isolateConsumerPipeline(t)
	repo, source := t.TempDir(), t.TempDir()
	t.Chdir(repo)
	writeSkill(t, source, "keep", "Keep selected", nil)
	path := config.ProjectConfigPath(repo)
	writeFile(t, path, fmt.Sprintf("apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources:\n  local: {directory: %q, source_harness: factory}\nresources:\n  local: [skill/team, skill/keep]\n", source))
	fake := newLayerMarketplaceServer(t)
	registry := fake.addRegistry(t, "source")
	fake.addSkill(t, registry, "team")
	pins := layerPreparePins(t, fake, "skill", "team")
	if _, err := mutateRollbackMarketplace(path, config.MarketplaceEntry{URL: fake.URL, InstanceID: fake.instanceID}, pins, nil); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	opts := RemoveOptions{RepoRoot: repo, ResourceName: "team", Scope: ScopeRepo}
	if _, err := Remove(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "--from") {
		t.Fatalf("expected source ambiguity, got %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, before) {
		t.Fatalf("refusal changed selections: %v\n%s", err, after)
	}
	opts.FromURL = source
	if _, err := Remove(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadRootConfigFromPath(path)
	if err != nil || len(cfg.Registries) != 1 || !slices.Equal(cfg.Registries[0].Skills.Include, []string{"keep"}) ||
		len(cfg.Marketplaces) != 1 || len(cfg.Marketplaces[0].Resources) != 1 || cfg.Marketplaces[0].Resources[0].Name != "team" {
		t.Fatalf("wrong source removed: %#v / %v", cfg, err)
	}
}
