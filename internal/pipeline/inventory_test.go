package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	tmcfg "github.com/Adyen/agent-marketplace/internal/telemetry/config"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// spec: marketplace-api/mixed-hosted-and-git-inventory-remains-complete
func TestResolveEmitsInventoryAtSharedBoundary(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	exporter := newPipelineSpanExporter(t)
	ctx, tel := setupPipelineTelemetry(t, exporter)
	registryRoot := t.TempDir()
	writeSkill(t, registryRoot, "shared-inventory", "test", nil)
	marketplace := newLayerMarketplaceServer(t)
	hostedRegistry := marketplace.addRegistry(t, "awesome-ai")
	marketplace.addSkill(t, hostedRegistry, "canonical-review")
	hostedResource := marketplace.resources["awesome-ai/skill/canonical-review"]
	resolvedRevision := string(hostedResource.revision.ContentDigest)
	repoRoot := t.TempDir()
	repoPath := config.ProjectConfigPath(repoRoot)
	writeFile(t, filepath.Join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [factory]\n")
	writeFile(t, repoPath, fmt.Sprintf(`apiVersion: agent-marketplace/v4
sources:
  registry: {directory: %q, source_harness: claude}
  hosted: {marketplace: %q}
resources:
  registry: [skill/shared-inventory]
  hosted:
    - awesome-ai/skill/canonical-review: {as: local-alias, revision: %q}
`, registryRoot, marketplace.URL, resolvedRevision))
	lockData, err := lockfile.Encode(lockfile.Document{
		APIVersion: lockfile.APIVersionV2,
		Scope:      lockfile.ScopeRepo,
		Marketplaces: []lockfile.MarketplaceLock{{
			URL: marketplace.URL, InstanceID: marketplace.instanceID,
			RegistryBindings: []lockfile.MarketplaceRegistryBinding{{Name: hostedRegistry.Slug, RegistryID: string(hostedRegistry.ID)}},
			Resources: []lockfile.MarketplaceResourceLock{{
				RegistryName: hostedRegistry.Slug, RegistryID: string(hostedRegistry.ID), Kind: "skill", Name: "canonical-review",
				Revision: resolvedRevision, ContentDigest: lockfile.Digest(resolvedRevision), ArchiveDigest: lockfile.Digest(hostedResource.archiveDigest),
				Acquisition: lockfile.MarketplaceAcquisitionMirror,
			}},
		}},
	})
	if err != nil {
		t.Fatalf("encode repository lock: %v", err)
	}
	lockPath := filepath.Join(repoRoot, ".agents", "lock.yaml")
	writeFile(t, lockPath, string(lockData))
	lockBefore, err := os.Stat(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	marketplaceMode := resolver.MarketplaceResolveModeRefresh
	result := Resolve(ctx, ResolveOptions{
		Workspace:       mustWorkspace(t, repoRoot),
		CatalogMode:     catalog.LoadModeInspect,
		MarketplaceMode: &marketplaceMode,
		ConfigLoadMode:  ConfigLoadStrict,
		EffectiveOpts: config.LoadEffectiveOptions{
			OrganizationPath: filepath.Join(t.TempDir(), "missing-org.yaml"),
		},
	})
	if len(result.Errors) != 0 {
		t.Fatalf("Resolve errors: %v", result.Errors)
	}
	if len(result.Resolved) != 2 {
		t.Fatalf("representative non-TUI Resolve result = %#v", result.Resolved)
	}
	var hostedFound bool
	for _, artifact := range result.Resolved {
		if artifact.IsMarketplace {
			hostedFound = artifact.Name == "local-alias" && artifact.MarketplaceResourceName == "canonical-review" &&
				artifact.MarketplaceInstanceID == marketplace.instanceID && artifact.MarketplaceRegistryID == string(hostedRegistry.ID) &&
				artifact.Source == config.RepoCommitted
		}
	}
	if !hostedFound {
		t.Fatalf("shared Resolve did not retain hosted coordinate separately from installed alias: %#v", result.Resolved)
	}
	lockAfter, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	lockStatAfter, err := os.Stat(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(lockAfter, lockData) || lockStatAfter.Mode() != lockBefore.Mode() || !lockStatAfter.ModTime().Equal(lockBefore.ModTime()) {
		t.Fatal("inventory resolution changed owning repository lock bytes or metadata")
	}
	if err := tel.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown telemetry: %v", err)
	}
	for _, name := range []string{string(tmcfg.InventorySnapshotName), string(tmcfg.InventoryRegistryName), string(tmcfg.InventoryResourceName)} {
		if !exporter.hasMetric(name) {
			t.Errorf("shared Resolve did not emit %q", name)
		}
	}
	if exporter.hasMetric(string(tmcfg.InventoryOmissionsName)) {
		t.Fatal("shared Resolve omitted the mixed inventory")
	}
}

// spec: telemetry/fingerprints-and-observation-order-are-stable
func TestBuildInventorySnapshotDeterministicAcrossOrdering(t *testing.T) {
	first := inventoryResolveResult()
	second := inventoryResolveResult()
	reverse(first.TargetHarnesses)
	reverse(first.MergedCfg.Registries)
	reverse(first.Resolved)

	gotFirst, firstOmission, ok := BuildInventorySnapshot(first)
	if !ok || firstOmission != "" {
		t.Fatalf("first snapshot omitted: %q", firstOmission)
	}
	gotSecond, secondOmission, ok := BuildInventorySnapshot(second)
	if !ok || secondOmission != "" {
		t.Fatalf("second snapshot omitted: %q", secondOmission)
	}
	if !reflect.DeepEqual(gotFirst, gotSecond) {
		t.Fatalf("ordering changed canonical snapshot:\nfirst=%#v\nsecond=%#v", gotFirst, gotSecond)
	}
}

// spec: telemetry/inventory-sanitizes-registry-identity
func TestBuildInventorySnapshotRedactsLocationsAndNormalizesGitIdentity(t *testing.T) {
	result := ResolveResult{
		MergedCfg: &config.Config{Registries: []config.RegistryEntry{
			{URL: " /Users/alexander/private/catalog ", Path: "secret/subpath", Ref: "private", Source: config.RepoCommitted},
			{URL: "file:///Users/alexander/also-private", Path: "secret", Source: config.UserPersonal},
			{URL: "git@github.com:Adyen/example.git", Source: config.Organization},
			{URL: "https://token@GITHUB.COM/adyen/example/?auth=secret#fragment", Source: config.RepoPersonal},
		}},
		Resolved: []resolver.ResolvedArtifact{{
			Entry: catalog.Entry{Kind: ir.KindSkill, Name: "local-skill"}, RegistryURL: "/Users/alexander/private/catalog",
			RegistryPath: "secret/subpath", Ref: "private", Source: config.RepoCommitted,
		}},
	}

	snapshot, omission, ok := BuildInventorySnapshot(result)
	if !ok || omission != "" {
		t.Fatalf("snapshot omitted: %q", omission)
	}
	if snapshot.Registries[0].ID != "github.com/adyen/example" || snapshot.Registries[1].ID != "github.com/adyen/example" {
		t.Fatalf("equivalent Git transports have different identities: %#v", snapshot.Registries)
	}
	serialized := fmt.Sprintf("%#v", snapshot)
	for _, secret := range []string{"alexander", "private", "secret", "token", "auth", "fragment"} {
		if strings.Contains(strings.ToLower(serialized), secret) {
			t.Fatalf("snapshot leaked %q: %s", secret, serialized)
		}
	}
	localCount := 0
	for _, registry := range snapshot.Registries {
		if registry.ID == "local" {
			localCount++
			if registry.Location != "local" || registry.Path != "" || registry.Ref != "" {
				t.Fatalf("local registry was not fully redacted: %#v", registry)
			}
		}
	}
	if localCount != 2 {
		t.Fatalf("local registry count = %d, want 2", localCount)
	}
	if got := snapshot.Resources[0]; got.RegistryID != "local" || got.RegistryLocation != "local" || got.RegistryPath != "" || got.RegistryRef != "" {
		t.Fatalf("local resource registry was not fully redacted: %#v", got)
	}
}

// spec: telemetry/resolution-and-export-failures-do-not-become-inventory-success
func TestBuildInventorySnapshotSuppressesHardErrors(t *testing.T) {
	result := inventoryResolveResult()
	result.Warnings = []error{errors.New("soft warning")}
	if _, omission, ok := BuildInventorySnapshot(result); !ok || omission != "" {
		t.Fatalf("soft warnings suppressed snapshot: %q", omission)
	}
	result.Errors = []error{errors.New("hard error")}
	if snapshot, omission, ok := BuildInventorySnapshot(result); ok || omission != "" {
		t.Fatalf("hard error result = ok:%v omission:%q snapshot:%#v", ok, omission, snapshot)
	}
}

func inventoryResolveResult() ResolveResult {
	return ResolveResult{
		MergedCfg: &config.Config{Registries: []config.RegistryEntry{
			{URL: "https://github.com/Adyen/alpha.git", Ref: "main", Required: true, Source: config.Organization},
			{URL: "ssh://github.com/Adyen/beta.git", Path: "catalog", Ref: "v1", Default: true, Source: config.UserPersonal},
			{URL: "git@github.com:Adyen/gamma.git", Source: config.RepoCommitted},
			{URL: "https://github.com/Adyen/delta", Source: config.RepoPersonal},
		}},
		Resolved: []resolver.ResolvedArtifact{
			{Entry: catalog.Entry{Kind: ir.KindSkill, Name: "kept-after-filter"}, RegistryURL: "ssh://github.com/Adyen/beta.git", RegistryPath: "catalog", Ref: "v1", Source: config.RepoCommitted},
			{Entry: catalog.Entry{Kind: ir.KindCommand, Name: "deploy"}, RegistryURL: "https://github.com/Adyen/alpha.git", Ref: "main", Source: config.Organization, Required: true},
		},
		TargetHarnesses:     []hcc.Target{hcc.TargetFactory, hcc.TargetClaude},
		TargetHarnessSource: config.RepoPersonal,
	}
}

func reverse[T any](values []T) {
	for left, right := 0, len(values)-1; left < right; left, right = left+1, right-1 {
		values[left], values[right] = values[right], values[left]
	}
}
