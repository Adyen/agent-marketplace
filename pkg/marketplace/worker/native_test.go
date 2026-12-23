package worker

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/admin"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/ingest"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

// spec: marketplace-runtime-configuration/managed-native-roots-keep-their-assessment-bindings
func TestManagedNativeRegistry(t *testing.T) {
	ctx := t.Context()
	cfg := createTestConfig(t, "unused")
	cfg.Registries[0].Roots = []config.RegistryRoot{{Path: ".", SourceAdapter: "herdr-app"}}
	cfg.Registries[0].TargetProfileAssessments = map[string]string{"herdr-app": "builtin:herdr-app"}
	deps, svc := adoptTestRegistry(t, cfg)
	deps.Config.Registries = nil
	view, err := svc.Read(ctx, "test-mp")
	if err != nil {
		t.Fatal(err)
	}
	r := view.Snapshot.Registries[0]
	repo, _ := newManagedTelemetryRepo(t)
	writeNativeWorkerInputs(t, repo, map[string]string{"mods/demo/mod.json": `{}`, "mods/demo/main.js": "export {};\n"})
	runWorkerGit(t, repo, "add", "mods")
	runWorkerGit(t, repo, "commit", "-m", "add native mod")
	commit, err := testCommit(repo)
	if err != nil {
		t.Fatal(err)
	}
	clone := fakeClone(repo, commit, nil)
	if err := scheduleManaged(ctx, deps, "native"); err != nil {
		t.Fatal(err)
	}
	job, err := deps.MetadataStore.LeaseJob(ctx, "managed-refresh", "worker", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := processManagedRefresh(ctx, deps, job, "worker", clone); err != nil {
		t.Errorf("refresh without startup registry: %v", err)
	} else if revisions, err := deps.MetadataStore.ListResourceRevisions(ctx, store.ResourceCoordinate{
		Marketplace: "test-mp", Registry: r.ID, Kind: "herdr-app/mod", Name: "demo",
	}); err != nil || len(revisions) != 1 {
		t.Errorf("published mod: %v, %v", revisions, err)
	}

	deps.Config.Registries = cfg.Registries
	deps.Config.Registries[0].TargetProfileAssessments = map[string]string{"herdr-app": "stale.yaml"}
	m := admin.Mutation{Action: "upsert_registry", RegistryID: r.ID, Registry: &r, ExpectedRevision: view.Revision,
		Actor: store.ManagedActor{Issuer: "test", Subject: "operator"}, Reason: "edit native registry"}
	preview, err := svc.Preview(ctx, "test-mp", m)
	if err != nil {
		t.Fatalf("preview draft: %v", err)
	}
	result, failure := runManagedPreview(ctx, deps, preview, clone)
	if failure != nil || !slices.ContainsFunc(result.Roots[0].Resources, func(resource store.ManagedPreviewResource) bool {
		return resource.Kind == "herdr-app/mod" && resource.Name == "demo"
	}) {
		t.Fatalf("preview with stale startup binding: %+v, %+v", result, failure)
	}
	r.Roots = []store.RegistryRoot{{Path: ".", SourceAdapter: "unbound"}}
	if err := svc.Validate(ctx, "test-mp", m); !errors.Is(err, admin.ErrInvalidConfiguration) || !strings.Contains(err.Error(), "source_adapter") {
		t.Fatalf("unbound draft: %v", err)
	}
	r.Roots = []store.RegistryRoot{{Path: ".", SourceAdapter: "herdr-app"}}
	r.Slug = "native-registry"
	for _, action := range []string{"upsert_registry", "reindex", "pause", "resume"} {
		m.Action, m.RequestID, m.IdempotencyKey = action, action, action
		change, err := svc.Apply(ctx, "test-mp", m)
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		m.ExpectedRevision, m.Registry = change.Revision, nil
	}
}

func writeNativeWorkerInputs(t *testing.T, repo string, files map[string]string) {
	t.Helper()
	for path, raw := range files {
		name := filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func commitNativeWorkerInputs(t *testing.T, f *observationFixture) {
	t.Helper()
	runWorkerGit(t, f.repo, "add", ".")
	runWorkerGit(t, f.repo, "commit", "-m", "native test inputs")
	runWorkerGit(t, f.repo, "push", f.bare, "main")
}

// spec: marketplace-runtime-configuration/rule-change-at-the-same-commit
// spec: marketplace-runtime-configuration/invalid-or-conflicting-selection
func TestNativeWorkerReassessesAtSameCommit(t *testing.T) {
	f := newObservationFixture(t, 1)
	f.deps.MetadataStore = f.meta.(*refreshRequestRecorder).MetadataStore
	src := &f.cfg.Registries[0]
	harnessRoots := src.Roots
	src.Roots = []config.RegistryRoot{{Path: "native", SourceAdapter: "workbench"}}
	src.TargetProfileAssessments = map[string]string{"workbench": "adapters/first.yaml"}
	const profile = `apiVersion: agent-marketplace.io/adapter/v1
id: workbench
label: Workbench
platforms: [macos, linux]
roots: {user: {default: {macos: {base: home, path: .workbench}, linux: {base: home, path: .workbench}}, allowed_bases: [home]}}
kinds:
  tool:
    deliver: place
    into: [tools/]
    ingest: [{marker: "%s/*/entry.txt", name: directory, into: "%s/{name}/"}]
`
	writeNativeWorkerInputs(t, f.repo, map[string]string{
		"adapters/first.yaml":             fmt.Sprintf(profile, "first", "tools"),
		"adapters/second.yaml":            fmt.Sprintf(profile, "second", "tools"),
		"adapters/refuse.yaml":            fmt.Sprintf(profile, "second", "blocked"),
		"native/first/example/entry.txt":  "first source input\n",
		"native/second/example/entry.txt": "second source input\n",
		"other/second/example/entry.txt":  "different root at same commit\n",
	})
	commitNativeWorkerInputs(t, f)
	refresh := func(binding string) error {
		src.TargetProfileAssessments = map[string]string{"workbench": binding}
		return Reindex(f.ctx, f.deps, f.cfg, src.Slug)
	}
	if err := refresh("adapters/first.yaml"); err != nil {
		t.Fatal(err)
	}
	first := latestHead(t, f)
	old, err := f.meta.GetRegistryObservation(f.ctx, store.RegistryID(src.ID))
	if err != nil {
		t.Fatal(err)
	}
	if err := refresh("adapters/second.yaml"); err != nil {
		t.Fatal(err)
	}
	second := latestHead(t, f)
	current, err := f.meta.GetRegistryObservation(f.ctx, store.RegistryID(src.ID))
	if err != nil {
		t.Fatal(err)
	}
	if first.Commit != second.Commit || first.RegistryRevisionManifestDigest == second.RegistryRevisionManifestDigest ||
		current.SuccessfulGeneration == old.SuccessfulGeneration {
		t.Fatalf("same-commit refresh did not reassess: before=%#v after=%#v", first, second)
	}
	src.Roots = []config.RegistryRoot{{Path: "other", SourceAdapter: "workbench"}}
	if err := refresh("adapters/second.yaml"); err != nil {
		t.Fatalf("selected root changed at same commit: %v", err)
	}
	third := latestHead(t, f)
	if third.Commit != second.Commit || third.RegistryRevisionManifestDigest == second.RegistryRevisionManifestDigest {
		t.Fatalf("new root was not reassessed: before=%#v after=%#v", second, third)
	}
	coord := store.ResourceCoordinate{Marketplace: f.deps.Marketplace.ID, Registry: store.RegistryID(src.ID), Kind: "workbench/tool", Name: "example"}
	before, err := f.meta.ListResourceRevisions(f.ctx, coord)
	if err != nil || len(before) < 2 {
		t.Fatalf("native resource revisions = %v, %v", before, err)
	}
	if err := refresh("adapters/refuse.yaml"); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("invalid rules must refuse refresh: %v", err)
	}
	after, err := f.meta.ListResourceRevisions(f.ctx, coord)
	if err != nil || !reflect.DeepEqual(after, before) || !latestHead(t, f).Equal(third) {
		t.Fatalf("failed refresh changed publication: %v, %v", after, err)
	}

	src.TargetProfileAssessments = nil
	if err := Reindex(f.ctx, f.deps, f.cfg, src.Slug); err == nil || !strings.Contains(err.Error(), "matching assessment binding") {
		t.Fatalf("unbound native root must refuse refresh: %v", err)
	}
	after, err = f.meta.ListResourceRevisions(f.ctx, coord)
	if err != nil || !reflect.DeepEqual(after, before) || !latestHead(t, f).Equal(third) {
		t.Fatalf("unbound refresh changed publication: %v, %v", after, err)
	}

	src.Roots = harnessRoots
	if err := Reindex(f.ctx, f.deps, f.cfg, src.Slug); err != nil {
		t.Fatalf("switch to harness discovery at the same commit: %v", err)
	}
	switched := latestHead(t, f)
	if switched.Commit != third.Commit || !reflect.DeepEqual(switched.Roots, []store.RegistryRoot{{Path: ".agents", SourceHarness: "factory"}}) {
		t.Fatalf("switch did not publish the harness layout: %#v", switched)
	}
	writeNativeWorkerInputs(t, f.repo, map[string]string{".agents/commands/new.md": "A new command.\n"})
	commitNativeWorkerInputs(t, f)
	if err := Reindex(f.ctx, f.deps, f.cfg, src.Slug); err != nil {
		t.Fatalf("refresh after switching to harness discovery: %v", err)
	}
	if updated := latestHead(t, f); updated.Commit == switched.Commit {
		t.Fatalf("harness refresh did not advance the effective head: %#v", updated)
	}
}

func TestNativeWorkerLeavesUnrelatedPublicationUnchanged(t *testing.T) {
	f := newObservationFixture(t, 1)
	f.deps.MetadataStore = f.meta.(*refreshRequestRecorder).MetadataStore
	meta := f.deps.MetadataStore.(store.PublicationStore)
	src := f.cfg.Registries[0]
	id := store.RegistryID(src.ID)
	if err := Reindex(f.ctx, f.deps, f.cfg, src.Slug); err != nil {
		t.Fatal(err)
	}
	head := latestHead(t, f)
	registry, err := f.meta.GetRegistry(f.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := ingest.BuildRegistryRevision(f.ctx, f.cfg, f.deps.Marketplace.ID, registry, f.repo, head.Commit)
	if err != nil {
		t.Fatal(err)
	}
	const unrelatedID store.PublicationID = "existing-harness-publication"
	if err := store.PublishRegistryRevision(f.ctx, f.deps.MetadataStore, f.deps.BlobStore, store.RegistryRevisionPublication{
		PublicationID: unrelatedID, ExpectedHeadCommit: head.Commit, Occurrence: rev.Occurrence,
		Resources: rev.Resources, ResourceOccurrences: rev.ResourceOccurrences, Assessments: rev.Assessments,
		Collections: rev.Collections, ManifestPayload: rev.ManifestPayload, ExtraBlobs: rev.ExtraBlobs,
		InspectionBlobs: rev.InspectionBlobs,
	}); err != nil {
		t.Fatal(err)
	}
	if err := Reindex(f.ctx, f.deps, f.cfg, src.Slug); err != nil {
		t.Fatal(err)
	}
	if pub, err := meta.CurrentRegistryPublication(f.ctx, id); err != nil || pub.ID != unrelatedID {
		t.Fatalf("unchanged harness refresh replaced an unrelated publication: ID=%q, err=%v", pub.ID, err)
	}
}

// spec: native-adapter-ingestion/unsafe-or-incomplete-package-is-refused
// spec: native-adapter-ingestion/competing-matches-are-ambiguous
func TestNativeWorkerRefusalPreservesPublication(t *testing.T) {
	for _, failure := range []string{"checkout-symlink", "helper-unbundled", "limits-exceeded", "conflicting ownership"} {
		t.Run(failure, func(t *testing.T) {
			f := newObservationFixture(t, 1)
			src := &f.cfg.Registries[0]
			src.Roots = []config.RegistryRoot{{Path: ".", SourceAdapter: "herdr-app"}}
			src.TargetProfileAssessments = map[string]string{"herdr-app": "builtin:herdr-app"}
			writeNativeWorkerInputs(t, f.repo, map[string]string{"mods/good/mod.json": `{}`, "mods/good/main.js": "export {};\n"})
			commitNativeWorkerInputs(t, f)
			if err := Reindex(f.ctx, f.deps, f.cfg, src.Slug); err != nil {
				t.Fatal(err)
			}
			head := latestHead(t, f)
			files := map[string]string{"mods/alternate/mod.json": `{}`, "mods/unsafe/mod.json": `{}`}
			switch failure {
			case "helper-unbundled":
				files["mods/unsafe/main.js"] = `import "./missing.js";`
			case "limits-exceeded":
				for i := range 64 {
					files[fmt.Sprintf("mods/unsafe/f%d.js", i)] = "export {};\n"
				}
			case "conflicting ownership":
				src.Roots = append(src.Roots, config.RegistryRoot{Path: "other", SourceAdapter: "herdr-app"})
				files["mods/unsafe/keys.json"] = `{"global":{"demo":{"command":"unsafe"}}}`
				files["other/mods/elsewhere/mod.json"] = "{}"
				files["other/mods/elsewhere/keys.json"] = `{"global":{"demo":{"command":"elsewhere"}}}`
			}
			writeNativeWorkerInputs(t, f.repo, files)
			if failure == "checkout-symlink" {
				if err := os.Symlink("../good/main.js", filepath.Join(f.repo, "mods/unsafe/link.js")); err != nil {
					t.Fatal(err)
				}
			}
			commitNativeWorkerInputs(t, f)
			if err := Reindex(f.ctx, f.deps, f.cfg, src.Slug); err == nil || !strings.Contains(err.Error(), failure) {
				t.Fatalf("expected %s, got %v", failure, err)
			}
			coord := store.ResourceCoordinate{Marketplace: f.deps.Marketplace.ID, Registry: store.RegistryID(src.ID), Kind: "herdr-app/mod", Name: "alternate"}
			rows, err := f.meta.ListResourceRevisions(f.ctx, coord)
			if err != nil || len(rows) != 0 || !latestHead(t, f).Equal(head) {
				t.Fatalf("failed refresh published part of the candidate: %v, %v", rows, err)
			}
		})
	}
}
