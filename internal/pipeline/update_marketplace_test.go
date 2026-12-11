package pipeline

import (
	"context"
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/config"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func testMarketplaceUpdateReconcile(_ context.Context, _, _ string, _ []RefBump, edits []StagedConfigEdit, lockEdits []StagedLockEdit, _ []MarketplacePinUpdate) (DependencyLockView, error) {
	for _, edit := range edits {
		if err := os.MkdirAll(filepath.Dir(edit.Path), 0o755); err != nil {
			return DependencyLockView{}, err
		}
		if err := os.WriteFile(edit.Path, edit.Bytes, edit.Mode); err != nil {
			return DependencyLockView{}, err
		}
	}
	for _, edit := range lockEdits {
		if err := os.MkdirAll(filepath.Dir(edit.Path), 0o755); err != nil {
			return DependencyLockView{}, err
		}
		if err := os.WriteFile(edit.Path, edit.Bytes, edit.Mode); err != nil {
			return DependencyLockView{}, err
		}
	}
	return DependencyLockView{}, nil
}

type marketplaceUpdateFixture struct {
	server             *httptest.Server
	repoRoot           string
	configPath         string
	pin                config.MarketplaceResourcePin
	latest             store.AssessedResourceRevision
	latestDigest       string
	archiveDigest      string
	priorArchiveDigest string
	priorArtifact      []byte
	artifact           []byte
	artifactRequests   int
	latestHook         func()
}

func newMarketplaceUpdateFixture(t *testing.T, failArtifact bool) *marketplaceUpdateFixture {
	t.Helper()
	prior, err := hccartifact.FromIR(ir.NewSkill("review", "Review", "Previously reviewed content", []string{"user"}, nil, ir.SourceRef{}))
	if err != nil {
		t.Fatal(err)
	}
	prior.Manifest.RegistryID = "src"
	prior.Manifest.RegistrySlug = "old-source"
	priorRaw, priorArchiveDigest, err := hccartifact.Encode(prior)
	if err != nil {
		t.Fatal(err)
	}
	digestOld := prior.Manifest.ContentDigest
	skill := ir.NewSkill("review", "Review", "Review carefully "+t.TempDir(), []string{"user"}, nil, ir.SourceRef{})
	canonical, err := hccartifact.FromIR(skill)
	if err != nil {
		t.Fatal(err)
	}
	canonical.Manifest.RegistryID = "src"
	canonical.Manifest.RegistrySlug = "renamed-source"
	raw, archiveDigest, err := hccartifact.Encode(canonical)
	if err != nil {
		t.Fatal(err)
	}
	latestDigest := canonical.Manifest.ContentDigest
	fixture := &marketplaceUpdateFixture{
		repoRoot:     filepath.Join(t.TempDir(), "repo"),
		pin:          config.MarketplaceResourcePin{RegistryID: "src", RegistrySlug: "old-source", Kind: "skill", Name: "review", Revision: "old-revision", Digest: digestOld, Acquisition: config.MarketplaceAcquisitionMirror},
		latestDigest: latestDigest, archiveDigest: archiveDigest, priorArchiveDigest: priorArchiveDigest, priorArtifact: priorRaw, artifact: raw,
	}
	fixture.latest = testAssessedResourceRevision(t, store.ResourceRevision{Coordinate: store.ResourceCoordinate{Marketplace: "mp", Registry: "src", Kind: "skill", Name: "review"}, ContentDigest: store.RevisionDigest(latestDigest), ArchiveDigest: store.ArchiveDigest(archiveDigest)}, store.AssessmentDecisionAllow, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/agent-marketplace.json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("mp", "https://example.com"))
	})
	mux.HandleFunc("/api/v1/registries/", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(mpapi.RegistryDTO{ID: "src", Slug: "renamed-source", Origins: []string{"https://git.example/repo.git"}, Ref: "main", Roots: []store.RegistryRoot{{Path: ".agents"}}, Acquisition: store.AcquisitionMirror, Listed: true})
	})
	serveLatest := func(w http.ResponseWriter, r *http.Request) {
		if fixture.latestHook != nil {
			fixture.latestHook()
		}
		_ = json.NewEncoder(w).Encode(fixture.latest)
	}
	mux.HandleFunc("/api/v1/resources/renamed-source/skill/review", serveLatest)
	mux.HandleFunc("/api/v1/resources/src/skill/review/revisions/", serveLatest)
	mux.HandleFunc("/api/v1/artifacts/", func(w http.ResponseWriter, r *http.Request) {
		fixture.artifactRequests++
		if failArtifact {
			http.Error(w, "prefetch failed", http.StatusBadGateway)
			return
		}
		_, _ = w.Write(fixture.artifact)
	})
	fixture.server = httptest.NewServer(mux)
	t.Cleanup(fixture.server.Close)
	fixture.configPath = filepath.Join(fixture.repoRoot, ".agents", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(fixture.configPath), 0o755); err != nil {
		t.Fatal(err)
	}
	return fixture
}

type missingPinEnv struct {
	home, repo, configPath, lockPath string
	fake                             *layerMarketplaceServer
	registry                         store.Registry
	entry                            config.MarketplaceEntry
}

func seedMissingPinEnv(t *testing.T) *missingPinEnv {
	t.Helper()
	home := isolateConsumerPipeline(t)
	env := &missingPinEnv{home: home, repo: t.TempDir(), fake: newLayerMarketplaceServer(t)}
	env.configPath = filepath.Join(home, ".agents", "config.yaml")
	env.lockPath = filepath.Join(home, ".agents", "lock.yaml")
	writeFileMode(t, env.configPath, "apiVersion: agent-marketplace/v4\nharnesses: [devin]\n", 0o600)
	env.registry = env.fake.addRegistry(t, "source")
	env.entry = config.MarketplaceEntry{URL: env.fake.URL, InstanceID: env.fake.instanceID}
	return env
}

// spec: update-output/missing-resource-is-kept-while-other-pins-update
// spec: update-output/the-warning-repeats-on-every-update
// spec: update-output/lock-and-outputs-agree-after-a-partial-update
func TestUpdateContinuesPastMissingMarketplacePin(t *testing.T) {
	env := seedMissingPinEnv(t)
	home, repo, configPath, lockPath := env.home, env.repo, env.configPath, env.lockPath
	fake, registry, entry := env.fake, env.registry, env.entry
	fake.addSkill(t, registry, "stay")
	fake.addSkill(t, registry, "gone")
	installV4MarketplaceLayer(t, repo, configPath, entry,
		layerPreparePins(t, fake, "skill", "stay"), layerPreparePins(t, fake, "skill", "gone"))

	goneRecord := *marketplaceLockResource(layerMarketplaceLockDoc(t, lockPath), "skill", "gone")
	configBytes, configStat := layerFreezeFile(t, configPath)
	fake.setSkill(t, registry, "stay", "stay body v2")
	fake.missing["skill/gone"] = true

	result, err := Update(context.Background(), UpdateOptions{RepoRoot: repo, DependencyReconcile: testMarketplaceUpdateReconcile})
	if err != nil || result == nil {
		t.Fatalf("update = (%#v, %v), want a successful result", result, err)
	}
	if result.UpdatedMarketplacePins != 1 || result.SkippedMarketplacePins != 1 {
		t.Fatalf("Marketplace result = %#v, want one update and one skip", result)
	}
	if len(result.Warnings) != 1 {
		t.Fatalf("update warnings = %v, want one removed-resource warning", result.Warnings)
	}
	for _, want := range []string{fake.URL, string(registry.ID) + "/skill/gone", "pinned revision kept", "agent-marketplace remove gone"} {
		if !strings.Contains(result.Warnings[0].Error(), want) {
			t.Fatalf("removed-resource warning %q does not name %q", result.Warnings[0], want)
		}
	}
	layerAssertFileUnchanged(t, configPath, configBytes, configStat)
	doc := layerMarketplaceLockDoc(t, lockPath)
	if got := marketplaceLockResource(doc, "skill", "gone"); got == nil || !reflect.DeepEqual(*got, goneRecord) {
		t.Fatalf("missing pin lock record changed: got %#v, want %#v", got, goneRecord)
	}
	stay := marketplaceLockResource(doc, "skill", "stay")
	latest := fake.resources["source/skill/stay"].revision
	if stay == nil || string(stay.ContentDigest) != string(latest.ContentDigest) {
		t.Fatalf("stay lock record = %#v, want latest %s", stay, latest.ContentDigest)
	}
	staySkill, err := os.ReadFile(filepath.Join(home, ".config", "devin", "skills", "stay", "SKILL.md"))
	if err != nil || !strings.Contains(string(staySkill), "stay body v2") {
		t.Fatalf("updated stay output = %q, %v", staySkill, err)
	}
	lockAfterFirstUpdate, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}

	repeated, err := Update(context.Background(), UpdateOptions{RepoRoot: repo, DependencyReconcile: testMarketplaceUpdateReconcile})
	if err != nil || repeated == nil || len(repeated.Warnings) != 1 ||
		repeated.Warnings[0].Error() != result.Warnings[0].Error() {
		t.Fatalf("repeated update = (%#v, %v), want the same warning", repeated, err)
	}
	lockAfterRepeat, err := os.ReadFile(lockPath)
	if err != nil || string(lockAfterRepeat) != string(lockAfterFirstUpdate) {
		t.Fatalf("repeated update changed the lock: %v", err)
	}
}

// spec: update-output/every-missing-resource-is-named
// spec: update-output/only-missing-resources-change-nothing
func TestUpdateWithOnlyMissingMarketplacePinsChangesNothing(t *testing.T) {
	env := seedMissingPinEnv(t)
	repo, configPath, lockPath := env.repo, env.configPath, env.lockPath
	fake, registry, entry := env.fake, env.registry, env.entry
	fake.addSkill(t, registry, "one")
	fake.addSkill(t, registry, "two")
	installV4MarketplaceLayer(t, repo, configPath, entry,
		layerPreparePins(t, fake, "skill", "one"), layerPreparePins(t, fake, "skill", "two"))
	installed := Sync(context.Background(), ResolveOptions{Workspace: mustWorkspace(t, repo)})
	if len(installed.Errors) != 0 {
		t.Fatalf("materialize Marketplace pins: %v", installed.Errors)
	}
	configBytes, configStat := layerFreezeFile(t, configPath)
	lockBytes, lockStat := layerFreezeFile(t, lockPath)
	onePath := filepath.Join(env.home, ".config", "devin", "skills", "one", "SKILL.md")
	twoPath := filepath.Join(env.home, ".config", "devin", "skills", "two", "SKILL.md")
	oneBytes, oneStat := layerFreezeFile(t, onePath)
	twoBytes, twoStat := layerFreezeFile(t, twoPath)
	fake.missing["skill/one"] = true
	fake.missing["skill/two"] = true

	reconciled := false
	result, err := Update(context.Background(), UpdateOptions{RepoRoot: repo, DependencyReconcile: func(ctx context.Context, a, b string, bumps []RefBump, edits []StagedConfigEdit, lockEdits []StagedLockEdit, missingPins []MarketplacePinUpdate) (DependencyLockView, error) {
		reconciled = true
		return testMarketplaceUpdateReconcile(ctx, a, b, bumps, edits, lockEdits, missingPins)
	}})
	if result == nil || err != nil || len(result.Warnings) != 2 {
		t.Fatalf("update = (%#v, %v), want two warnings and no error", result, err)
	}
	for _, want := range []string{"one", "two"} {
		found := false
		for _, warning := range result.Warnings {
			found = found || strings.Contains(warning.Error(), "/skill/"+want)
		}
		if !found {
			t.Fatalf("removed-resource warnings %v do not name %q", result.Warnings, want)
		}
	}
	if reconciled || result.UpdatedMarketplacePins != 0 {
		t.Fatalf("missing-only update reconciled=%t updated=%d, want no staging or sync", reconciled, result.UpdatedMarketplacePins)
	}
	layerAssertFileUnchanged(t, configPath, configBytes, configStat)
	layerAssertFileUnchanged(t, lockPath, lockBytes, lockStat)
	layerAssertFileUnchanged(t, onePath, oneBytes, oneStat)
	layerAssertFileUnchanged(t, twoPath, twoBytes, twoStat)
}

// spec: update-output/missing-collection-is-kept
func TestUpdateKeepsMissingMarketplaceCollection(t *testing.T) {
	env := seedMissingPinEnv(t)
	repo, configPath, lockPath := env.repo, env.configPath, env.lockPath
	fake, registry, entry := env.fake, env.registry, env.entry
	fake.addSkill(t, registry, "stay")
	installV4MarketplaceLayer(t, repo, configPath, entry,
		layerCollectionPins(t, fake, "review", "bundle"), layerPreparePins(t, fake, "skill", "stay"))

	oldDoc := layerMarketplaceLockDoc(t, lockPath)
	collectionRecord := *marketplaceLockResource(oldDoc, "collection", "bundle")
	leafRecord := *marketplaceLockResource(oldDoc, "skill", "review")
	fake.setSkill(t, registry, "stay", "stay body v2")
	fake.missing["collection/bundle"] = true

	result, err := Update(context.Background(), UpdateOptions{RepoRoot: repo, DependencyReconcile: testMarketplaceUpdateReconcile})
	if err != nil || result == nil || len(result.Warnings) != 1 {
		t.Fatalf("update = (%#v, %v), want one warning and no error", result, err)
	}
	if !strings.Contains(result.Warnings[0].Error(), "/collection/bundle") {
		t.Fatalf("removed-resource warning %q does not name the collection", result.Warnings[0])
	}
	if result.UpdatedMarketplacePins != 1 {
		t.Fatalf("Marketplace result = %#v, want the stay pin updated", result)
	}
	doc := layerMarketplaceLockDoc(t, lockPath)
	if got := marketplaceLockResource(doc, "collection", "bundle"); got == nil || !reflect.DeepEqual(*got, collectionRecord) {
		t.Fatalf("collection lock record changed: got %#v, want %#v", got, collectionRecord)
	}
	if got := marketplaceLockResource(doc, "skill", "review"); got == nil || !reflect.DeepEqual(*got, leafRecord) {
		t.Fatalf("collection leaf lock record changed: got %#v, want %#v", got, leafRecord)
	}
	stay := marketplaceLockResource(doc, "skill", "stay")
	latest := fake.resources["source/skill/stay"].revision
	if stay == nil || string(stay.ContentDigest) != string(latest.ContentDigest) {
		t.Fatalf("stay lock record = %#v, want latest %s", stay, latest.ContentDigest)
	}
}

// spec: update-output/required-removed-pin-names-its-required-entry
func TestUpdateWarnsForRequiredRemovedMarketplacePin(t *testing.T) {
	env := seedMissingPinEnv(t)
	fake, registry, entry := env.fake, env.registry, env.entry
	fake.addSkill(t, registry, "required-skill")
	installV4MarketplaceLayer(t, env.repo, env.configPath, entry, layerPreparePins(t, fake, "skill", "required-skill"))
	data, err := os.ReadFile(env.configPath)
	if err != nil {
		t.Fatal(err)
	}
	required := strings.Replace(string(data), "\n    include:", "\n    required: true\n    include:", 1)
	if required == string(data) {
		t.Fatalf("config has no Marketplace include group to mark required:\n%s", data)
	}
	writeFileMode(t, env.configPath, required, 0o600)
	fake.missing["skill/required-skill"] = true

	result, err := Update(context.Background(), UpdateOptions{RepoRoot: env.repo, DependencyReconcile: testMarketplaceUpdateReconcile})
	if err != nil || result == nil || len(result.Warnings) != 1 {
		t.Fatalf("update = (%#v, %v), want required-pin warning and no error", result, err)
	}
	alias := result.MarketplacePins[0].Entry.Alias
	for _, want := range []string{"/skill/required-skill", "resources." + alias + ".required", "resources." + alias + ".include"} {
		if !strings.Contains(result.Warnings[0].Error(), want) {
			t.Fatalf("required warning %q does not name %q", result.Warnings[0], want)
		}
	}
	if strings.Contains(result.Warnings[0].Error(), "agent-marketplace remove") {
		t.Fatalf("required warning suggests removal: %q", result.Warnings[0])
	}
}

// spec: marketplace-api/locked-archive-evidence-refreshes-on-identical-content
func TestPlanMarketplaceUpdateRefreshesDriftedArchiveEvidence(t *testing.T) {
	fixture := newMarketplaceUpdateFixture(t, false)
	fixture.pin.Digest = fixture.latestDigest
	fixture.pin.LockArchiveDigest = "sha256:" + strings.Repeat("0", 64)
	fixture.artifactRequests = 0
	entry := config.MarketplaceEntry{URL: fixture.server.URL, InstanceID: "mp", Source: config.RepoCommitted, Resources: []config.MarketplaceResourcePin{fixture.pin}}
	ec := &config.EffectiveConfig{Merged: &config.Config{Marketplaces: []config.MarketplaceEntry{entry}}, TargetHarnesses: []string{"factory"}}

	plans, err := planMarketplaceUpdates(context.Background(), UpdateOptions{RepoRoot: fixture.repoRoot}, ec)
	if err != nil {
		t.Fatalf("plan Marketplace update: %v", err)
	}
	if len(plans) != 1 || plans[0].Skipped || plans[0].ArchiveDigest != fixture.archiveDigest {
		t.Fatalf("plans = %#v, want evidence-refresh update to %q", plans, fixture.archiveDigest)
	}
	if fixture.artifactRequests != 1 {
		t.Fatalf("artifact requests = %d, want one verification fetch", fixture.artifactRequests)
	}
}
