package e2e_test

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/fsblob"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/sqlite"
)

func newServeReindexEnv(t *testing.T) *Env {
	t.Helper()
	env, _ := newServeReindexEnvWithURL(t)
	return env
}

func newServeReindexEnvWithURL(t *testing.T) (*Env, string) {
	t.Helper()
	return newServeReindexEnvWithFiles(t, nil)
}

func newServeReindexEnvWithFiles(t *testing.T, extraFiles map[string]string) (*Env, string) {
	t.Helper()
	env := newEnv(t)
	env.InitGitRepo()

	files := map[string]string{
		".agents/skills/review/SKILL.md": "---\nname: review\ndescription: Review code carefully\nlicense: MIT\n---\n\n# review\n",
	}
	maps.Copy(files, extraFiles)
	env.CreateBareRepo("serve-reg", files)
	gitServer := newGitHTTPServer(t, env.repos)
	t.Cleanup(gitServer.Close)
	regURL := gitServer.URL + "/serve-reg.git"

	cfg := fmt.Sprintf(`apiVersion: agent-marketplace.io/marketplace/v1
instance:
  id: e2e-serve-mp
  name: E2E Serve Marketplace
  canonical_url: https://example.com
storage:
  metadata:
    driver: sqlite
    dsn: marketplace.db
  blobs:
    driver: filesystem
    path: blobs
acquisition_default: mirror
refresh:
  interval: 1h
policy:
  hidden_content: reject
  license_allowlist:
    - MIT
    - Apache-2.0
  limits:
    repository_bytes: 104857600
    file_count: 1024
    file_bytes: 2097152
    artifact_bytes: 16777216
    clone_duration: 300s
    ingestion_duration: 120s
registries:
  - id: src-serve
    slug: serve-source
    origin: %s
    ref: main
    roots:
      - path: .agents
        source_harness: factory
`, regURL)
	env.WriteFile("/workspace/marketplace.yaml", cfg)
	return env, regURL
}

func openServeMetadata(t *testing.T, env *Env) *sqlite.Store {
	t.Helper()
	metadata := sqlite.New(env.mustResolvePath("/workspace/marketplace.db"))
	if err := metadata.Open(t.Context()); err != nil {
		t.Fatalf("open Marketplace metadata store: %v", err)
	}
	return metadata
}

// TestServeReindex verifies that `serve reindex` can load a Marketplace operator
// config, clone a configured registry, build artifacts, and publish a source
// revision.
func TestServeReindex(t *testing.T) {
	env := newServeReindexEnv(t)

	r := env.RunAM("serve", "reindex", "--config", "marketplace.yaml")
	if r.ExitCode != 0 {
		t.Fatalf("serve reindex exited %d:\n%s", r.ExitCode, r.Combined)
	}

	env.AssertFileExists("/workspace/marketplace.db")
	env.AssertFileExists("/workspace/blobs")
}

// spec: marketplace-publication/reindex-publishes-valid-content-beside-invalid-resources
func TestServeReindexSkipsInvalidResources(t *testing.T) {
	const invalidYAMLMarker = "private-invalid-yaml-marker"
	env, _ := newServeReindexEnvWithFiles(t, map[string]string{
		".agents/collections/external-registry/COLLECTION.yaml": "name: external-registry\nresources:\n  - name: review\n    registry: https://example.invalid/other.git\n",
		".agents/collections/external-ref/COLLECTION.yaml":      "name: external-ref\nresources:\n  - name: review\n    ref: another-branch\n",
		".agents/collections/parent-external/COLLECTION.yaml":   "name: parent-external\nincludes:\n  - name: external-registry\n",
		".agents/collections/missing-member/COLLECTION.yaml":    "name: missing-member\nresources:\n  - name: absent-skill\n",
		".agents/collections/missing-child/COLLECTION.yaml":     "name: missing-child\nincludes:\n  - name: absent-collection\n",
		".agents/collections/cycle-a/COLLECTION.yaml":           "name: cycle-a\nincludes:\n  - name: cycle-b\n",
		".agents/collections/cycle-b/COLLECTION.yaml":           "name: cycle-b\nincludes:\n  - name: cycle-a\n",
		".agents/collections/parent-cycle/COLLECTION.yaml":      "name: parent-cycle\nincludes:\n  - name: cycle-a\n",
		".agents/collections/malformed-yaml/COLLECTION.yaml":    "name: malformed-yaml\nresources: " + invalidYAMLMarker + "\n",
		".agents/collections/parent-malformed/COLLECTION.yaml":  "name: parent-malformed\nincludes:\n  - name: malformed-yaml\n",
		".agents/collections/unsupported-kind/COLLECTION.yaml":  "name: unsupported-kind\nresources:\n  - name: review\n  - name: review\n    kind: not-a-resource-kind\n",
		".agents/collections/empty-collection/COLLECTION.yaml":  "name: empty-collection\n",
		".agents/collections/duplicate-member/COLLECTION.yaml":  "name: duplicate-member\nresources:\n  - name: review\n  - name: review\n",
		".agents/collections/local/COLLECTION.yaml":             "name: local\nresources:\n  - name: review\n",
		".agents/skills/malformed/SKILL.md":                     "---\nname: malformed\nmetadata: [\n---\n\nMalformed skill\n",
	})

	r := env.RunAM("--debug", "serve", "reindex", "--config", "marketplace.yaml", "serve-source")
	if r.ExitCode != 0 {
		t.Fatalf("serve reindex exited %d:\n%s", r.ExitCode, r.Combined)
	}

	metadata := openServeMetadata(t, env)
	defer func() { _ = metadata.Close() }()
	coordinate := store.ResourceCoordinate{Marketplace: "e2e-serve-mp", Registry: "src-serve", Kind: "skill", Name: "review"}
	if _, err := metadata.GetLatestResourceRevision(t.Context(), coordinate); err != nil {
		t.Fatalf("load independent skill revision: %v", err)
	}
	coordinate.Kind, coordinate.Name = "collection", "local"
	if _, err := metadata.GetLatestResourceRevision(t.Context(), coordinate); err != nil {
		t.Fatalf("load independent collection revision: %v", err)
	}
	for _, name := range []string{
		"external-registry", "external-ref", "parent-external",
		"missing-member", "missing-child", "cycle-a", "cycle-b", "parent-cycle",
		"malformed-yaml", "parent-malformed", "unsupported-kind", "empty-collection", "duplicate-member",
	} {
		coordinate.Name = name
		if _, err := metadata.GetLatestResourceRevision(t.Context(), coordinate); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("collection %s: got %v, want not found", name, err)
		}
		env.AssertOutputContains(r, "code=marketplace.ingest.invalid-collection registry=src-serve collection="+name)
	}
	env.AssertOutputNotContains(r, invalidYAMLMarker)
	coordinate.Kind, coordinate.Name = "skill", "malformed"
	if _, err := metadata.GetLatestResourceRevision(t.Context(), coordinate); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("malformed skill: got %v, want not found", err)
	}
	env.AssertOutputContains(r, "code=ingest.factory.load-skill-failed")
	env.AssertOutputContains(r, "skills/malformed")
}

// spec: marketplace-publication/no-valid-resources-preserves-publication
func TestServeReindexAllInvalidPreservesPublication(t *testing.T) {
	env := newServeReindexEnv(t)
	if r := env.RunAM("serve", "reindex", "--config", "marketplace.yaml", "serve-source"); r.ExitCode != 0 {
		t.Fatalf("initial serve reindex exited %d:\n%s", r.ExitCode, r.Combined)
	}

	coordinate := store.ResourceCoordinate{Marketplace: "e2e-serve-mp", Registry: "src-serve", Kind: "skill", Name: "review"}
	metadata := openServeMetadata(t, env)
	baselineHistory, err := metadata.RegistryHistory(t.Context(), "src-serve")
	if err != nil {
		_ = metadata.Close()
		t.Fatalf("load baseline registry history: %v", err)
	}
	if len(baselineHistory) != 1 {
		_ = metadata.Close()
		t.Fatalf("baseline registry history has %d occurrences, want 1", len(baselineHistory))
	}
	baselineSkill, err := metadata.GetLatestResourceRevision(t.Context(), coordinate)
	if err != nil {
		_ = metadata.Close()
		t.Fatalf("load baseline skill revision: %v", err)
	}
	if err := metadata.Close(); err != nil {
		t.Fatalf("close Marketplace metadata store: %v", err)
	}

	clone := env.Exec("git", "clone", filepath.Join(env.repos, "serve-reg.git"), "all-invalid-source")
	if clone.ExitCode != 0 {
		t.Fatalf("git clone exited %d:\n%s", clone.ExitCode, clone.Combined)
	}
	env.WriteFile("/workspace/all-invalid-source/.agents/skills/review/SKILL.md", "---\nname: [invalid\n---\n")
	env.WriteFile("/workspace/all-invalid-source/.agents/collections/defaults/COLLECTION.yaml", "name: defaults\nresources:\n  - name: absent\n")
	stage := env.Exec("git", "-C", "all-invalid-source", "add", ".agents/skills/review/SKILL.md", ".agents/collections/defaults/COLLECTION.yaml")
	if stage.ExitCode != 0 {
		t.Fatalf("git add exited %d:\n%s", stage.ExitCode, stage.Combined)
	}
	commit := env.Exec("git", "-C", "all-invalid-source", "-c", "user.name=E2E Test", "-c", "user.email=e2e@test.local", "commit", "-q", "-m", "make source invalid")
	if commit.ExitCode != 0 {
		t.Fatalf("git commit exited %d:\n%s", commit.ExitCode, commit.Combined)
	}
	push := env.Exec("git", "-C", "all-invalid-source", "push", "origin", "main")
	if push.ExitCode != 0 {
		t.Fatalf("git push to local fixture exited %d:\n%s", push.ExitCode, push.Combined)
	}

	r := env.RunAM("--debug", "serve", "reindex", "--config", "marketplace.yaml", "serve-source")
	if r.ExitCode == 0 {
		t.Fatalf("serve reindex unexpectedly accepted an all-invalid source:\n%s", r.Combined)
	}
	env.AssertOutputContains(r, "no valid resources remain")
	env.AssertOutputContains(r, "code=marketplace.ingest.invalid-collection registry=src-serve collection=defaults")

	metadata = openServeMetadata(t, env)
	defer func() { _ = metadata.Close() }()
	currentHistory, err := metadata.RegistryHistory(t.Context(), "src-serve")
	if err != nil {
		t.Fatalf("load current registry history: %v", err)
	}
	if len(currentHistory) != len(baselineHistory) {
		t.Fatalf("registry history changed from %d to %d occurrences after all-invalid reindex", len(baselineHistory), len(currentHistory))
	}
	if !currentHistory[0].Equal(baselineHistory[0]) {
		t.Fatalf("current registry occurrence changed from %+v to %+v after all-invalid reindex", baselineHistory[0], currentHistory[0])
	}
	currentSkill, err := metadata.GetLatestResourceRevision(t.Context(), coordinate)
	if err != nil {
		t.Fatalf("load skill revision after all-invalid reindex: %v", err)
	}
	if currentSkill.ContentDigest != baselineSkill.ContentDigest {
		t.Fatalf("skill revision changed from %q to %q after all-invalid reindex", baselineSkill.ContentDigest, currentSkill.ContentDigest)
	}
}

func TestServeReindexRecursivelyIngestsParentRoot(t *testing.T) {
	env := newServeReindexEnv(t)
	config := strings.Replace(env.ReadFile("/workspace/marketplace.yaml"), "      - path: .agents\n        source_harness: factory\n", "      - path: .\n", 1)
	env.WriteFile("/workspace/marketplace.yaml", config)

	r := env.RunAM("serve", "reindex", "--config", "marketplace.yaml")
	if r.ExitCode != 0 {
		t.Fatalf("serve reindex exited %d:\n%s", r.ExitCode, r.Combined)
	}

	metadata := openServeMetadata(t, env)
	defer func() { _ = metadata.Close() }()
	coordinate := store.ResourceCoordinate{Marketplace: "e2e-serve-mp", Registry: "src-serve", Kind: "skill", Name: "review"}
	if _, err := metadata.GetLatestResourceRevision(t.Context(), coordinate); err != nil {
		t.Fatalf("load recursively indexed resource: %v", err)
	}
}

func TestServeReindexDoesNotProcessUnrelatedRefreshJobs(t *testing.T) {
	env := newServeReindexEnv(t)
	if r := env.RunAM("serve", "reindex", "--config", "marketplace.yaml"); r.ExitCode != 0 {
		t.Fatalf("initial serve reindex exited %d:\n%s", r.ExitCode, r.Combined)
	}

	metadata := openServeMetadata(t, env)
	unrelated := store.Job{
		ID:          "unrelated-refresh",
		Kind:        "refresh",
		Payload:     []byte(`{"registry_id":"missing-source"}`),
		MaxAttempts: 1,
		CreatedAt:   time.Now().Add(-time.Hour),
	}
	if err := metadata.EnqueueJob(t.Context(), unrelated); err != nil {
		_ = metadata.Close()
		t.Fatalf("enqueue unrelated refresh job: %v", err)
	}
	if err := metadata.Close(); err != nil {
		t.Fatalf("close Marketplace metadata store: %v", err)
	}

	r := env.RunAM("serve", "reindex", "--config", "marketplace.yaml", "serve-source")
	if r.ExitCode != 0 {
		t.Fatalf("serve reindex with unrelated job exited %d:\n%s", r.ExitCode, r.Combined)
	}

	metadata = openServeMetadata(t, env)
	defer func() { _ = metadata.Close() }()
	got, err := metadata.GetJob(t.Context(), unrelated.ID)
	if err != nil {
		t.Fatalf("load unrelated refresh job: %v", err)
	}
	if got.Status != store.JobStatusPending {
		t.Fatalf("unrelated refresh job status = %q, want %q", got.Status, store.JobStatusPending)
	}
}

func TestServeReindexTargetsOnlyRequestedRegistry(t *testing.T) {
	env := newServeReindexEnv(t)
	var requests atomic.Int32
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	defer broken.Close()
	env.WriteFile("/workspace/marketplace.yaml", env.ReadFile("/workspace/marketplace.yaml")+fmt.Sprintf(`  - id: broken-source
    slug: broken-source
    origin: %s/broken.git
    ref: main
    roots:
      - path: .agents
        source_harness: factory
`, broken.URL))

	r := env.RunAM("serve", "reindex", "--config", "marketplace.yaml", "src-serve")
	if r.ExitCode != 0 {
		t.Fatalf("targeted serve reindex exited %d:\n%s", r.ExitCode, r.Combined)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("targeted reindex contacted unrelated registry %d time(s)", got)
	}

	metadata := openServeMetadata(t, env)
	defer func() { _ = metadata.Close() }()
	target, err := metadata.GetRegistry(t.Context(), "src-serve")
	if err != nil {
		t.Fatalf("load targeted registry: %v", err)
	}
	if target.RefreshStatus != store.RegistryRefreshStatusOK {
		t.Fatalf("targeted registry status = %q, want %q", target.RefreshStatus, store.RegistryRefreshStatusOK)
	}
	if _, err := metadata.GetRegistry(t.Context(), "broken-source"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unrelated registry state error = %v, want %v", err, store.ErrNotFound)
	}
}

func TestServeReindexSameCommitIsIdempotent(t *testing.T) {
	env := newServeReindexEnv(t)
	for _, selector := range []string{"serve-source", "src-serve"} {
		if r := env.RunAM("serve", "reindex", "--config", "marketplace.yaml", selector); r.ExitCode != 0 {
			t.Fatalf("serve reindex %q exited %d:\n%s", selector, r.ExitCode, r.Combined)
		}
	}

	metadata := openServeMetadata(t, env)
	defer func() { _ = metadata.Close() }()
	history, err := metadata.RegistryHistory(t.Context(), "src-serve")
	if err != nil {
		t.Fatalf("load registry history: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("registry history has %d occurrences after unchanged reindex, want 1", len(history))
	}
}

func TestServeReindexRepairsMissingArchiveAtSameCommit(t *testing.T) {
	env := newServeReindexEnv(t)
	env.MustRunAM("serve", "reindex", "--config", "marketplace.yaml")
	meta := openServeMetadata(t, env)
	coord := store.ResourceCoordinate{Marketplace: "e2e-serve-mp", Registry: "src-serve", Kind: "skill", Name: "review"}
	revision, err := meta.GetLatestResourceRevision(t.Context(), coord)
	if err != nil {
		t.Fatal(err)
	}
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	blobs := fsblob.New(filepath.Join(env.workspace, "blobs"))
	archive, err := blobs.Get(t.Context(), revision.ArchiveDigest)
	if err != nil {
		t.Fatal(err)
	}
	if err := blobs.Delete(t.Context(), revision.ArchiveDigest); err != nil {
		t.Fatal(err)
	}
	env.MustRunAM("serve", "reindex", "--config", "marketplace.yaml")
	got, err := blobs.Get(t.Context(), revision.ArchiveDigest)
	if err != nil || !bytes.Equal(got, archive) {
		t.Fatalf("same-commit reindex did not restore published archive %s: %v", revision.ArchiveDigest, err)
	}
}

func TestServeReindexSameCommitReappliesLicensePolicy(t *testing.T) {
	env := newServeReindexEnv(t)
	coordinate := store.ResourceCoordinate{Marketplace: "e2e-serve-mp", Registry: "src-serve", Kind: "skill", Name: "review"}
	reindex := func() store.AssessedResourceRevision {
		t.Helper()
		if r := env.RunAM("serve", "reindex", "--config", "marketplace.yaml"); r.ExitCode != 0 {
			t.Fatalf("serve reindex exited %d:\n%s", r.ExitCode, r.Combined)
		}
		meta := openServeMetadata(t, env)
		defer func() { _ = meta.Close() }()
		revision, err := meta.GetLatestResourceRevision(t.Context(), coordinate)
		if err != nil {
			t.Fatal(err)
		}
		return revision
	}
	before := reindex()
	if before.Assessment.Decision != store.AssessmentDecisionAllow {
		t.Fatalf("initial assessment = %s, want allow", before.Assessment.Decision)
	}
	config := env.ReadFile("/workspace/marketplace.yaml")
	env.WriteFile("/workspace/marketplace.yaml", strings.Replace(config, "    - MIT\n", "", 1))
	after := reindex()
	if after.Occurrence.Commit != before.Occurrence.Commit || after.ContentDigest != before.ContentDigest ||
		after.Assessment.Decision != store.AssessmentDecisionReject {
		t.Fatalf("expected a new reject assessment of the same source: before=%+v after=%+v", before, after)
	}
}

func TestServeReindexFailurePreservesLastGoodRevision(t *testing.T) {
	env := newServeReindexEnv(t)
	if r := env.RunAM("serve", "reindex", "--config", "marketplace.yaml", "serve-source"); r.ExitCode != 0 {
		t.Fatalf("initial serve reindex exited %d:\n%s", r.ExitCode, r.Combined)
	}

	coordinate := store.ResourceCoordinate{Marketplace: "e2e-serve-mp", Registry: "src-serve", Kind: "skill", Name: "review"}
	metadata := openServeMetadata(t, env)
	baseline, err := metadata.GetLatestResourceRevision(t.Context(), coordinate)
	if err != nil {
		_ = metadata.Close()
		t.Fatalf("load baseline resource revision: %v", err)
	}
	if err := metadata.Close(); err != nil {
		t.Fatalf("close Marketplace metadata store: %v", err)
	}

	config := env.ReadFile("/workspace/marketplace.yaml")
	root := "      - path: .agents\n        source_harness: factory\n"
	if !strings.Contains(config, root) {
		t.Fatal("serve fixture config does not contain the expected registry root")
	}
	env.WriteFile("/workspace/marketplace.yaml", strings.Replace(config, root, root+root, 1))
	r := env.RunAM("serve", "reindex", "--config", "marketplace.yaml", "serve-source")
	if r.ExitCode == 0 {
		t.Fatalf("serve reindex unexpectedly accepted duplicate registry roots:\n%s", r.Combined)
	}

	metadata = openServeMetadata(t, env)
	defer func() { _ = metadata.Close() }()
	current, err := metadata.GetLatestResourceRevision(t.Context(), coordinate)
	if err != nil {
		t.Fatalf("load resource revision after failed reindex: %v", err)
	}
	if current.ContentDigest != baseline.ContentDigest {
		t.Fatalf("failed reindex replaced last good digest %q with %q", baseline.ContentDigest, current.ContentDigest)
	}
	history, err := metadata.RegistryHistory(t.Context(), "src-serve")
	if err != nil {
		t.Fatalf("load registry history after failed reindex: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("registry history has %d occurrences after failed reindex, want 1", len(history))
	}
	registry, err := metadata.GetRegistry(t.Context(), "src-serve")
	if err != nil {
		t.Fatalf("load registry after failed reindex: %v", err)
	}
	if registry.RefreshStatus != store.RegistryRefreshStatusFailed || registry.RefreshError == "" {
		t.Fatalf("failed registry status = %q, error = %q", registry.RefreshStatus, registry.RefreshError)
	}
}

func TestServeReindexAllContinuesAfterFailures(t *testing.T) {
	env, registryURL := newServeReindexEnvWithURL(t)
	if r := env.RunAM("serve", "reindex", "--config", "marketplace.yaml"); r.ExitCode != 0 {
		t.Fatalf("seed failed (exit %d):\n%s", r.ExitCode, r.Combined)
	}
	ctx := t.Context()
	coordinate := store.ResourceCoordinate{Marketplace: "e2e-serve-mp", Registry: "src-serve", Kind: "skill", Name: "review"}
	seed := openServeMetadata(t, env)
	lastGood, err := seed.GetLatestResourceRevision(ctx, coordinate)
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	blobs := fsblob.New(filepath.Join(env.workspace, "blobs"))
	placeholder := store.PlaceholderArchiveKey(lastGood.ArchiveDigest)
	original, err := blobs.Get(ctx, placeholder)
	if err != nil {
		t.Fatal(err)
	}
	missing := store.ArchiveDigest(lastGood.Assessment.InspectionManifestDigest)
	for _, digest := range []store.ArchiveDigest{placeholder, missing} {
		if err := blobs.Delete(ctx, digest); err != nil {
			t.Fatal(err)
		}
	}
	config := env.ReadFile("/workspace/marketplace.yaml")
	root := "      - path: .agents\n        source_harness: factory\n"
	config = strings.Replace(config, root, root+root, 1)
	config += fmt.Sprintf(`  - id: src-good
    slug: good-source
    origin: %s
    ref: main
    roots:
      - path: .agents
        source_harness: factory
  - id: src-bad-two
    slug: bad-source-two
    origin: %s
    ref: main
    roots:
      - path: .agents
        source_harness: factory
      - path: .agents
        source_harness: factory
`, registryURL, registryURL)
	env.WriteFile("/workspace/marketplace.yaml", config)

	r := env.RunAM("serve", "reindex", "--config", "marketplace.yaml")
	if r.ExitCode == 0 || !strings.Contains(r.Combined, `reindex registry "src-serve"`) || !strings.Contains(r.Combined, `reindex registry "src-bad-two"`) {
		t.Fatalf("all-registry reindex result = exit %d:\n%s", r.ExitCode, r.Combined)
	}
	if !strings.Contains(r.Combined, fmt.Sprintf("%v: %s", store.ErrBlobMissing, missing)) {
		t.Fatalf("partial failure did not report the missing inspection manifest:\n%s", r.Combined)
	}
	got, err := blobs.Get(ctx, placeholder)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("partial failure did not restore the last-good archive's placeholder: %v", err)
	}

	metadata := openServeMetadata(t, env)
	defer func() { _ = metadata.Close() }()
	current, err := metadata.GetLatestResourceRevision(ctx, coordinate)
	if err != nil || current.ContentDigest != lastGood.ContentDigest || current.ArchiveDigest != lastGood.ArchiveDigest {
		t.Fatalf("partial failure changed last-good publication: %+v, %v", current.ResourceRevision, err)
	}
	good, err := metadata.GetRegistry(t.Context(), "src-good")
	if err != nil {
		t.Fatalf("load successful registry after sibling failures: %v", err)
	}
	if good.RefreshStatus != store.RegistryRefreshStatusOK {
		t.Fatalf("successful registry status = %q, want %q", good.RefreshStatus, store.RegistryRefreshStatusOK)
	}
	for _, id := range []store.RegistryID{"src-serve", "src-bad-two"} {
		failed, err := metadata.GetRegistry(t.Context(), id)
		if err != nil {
			t.Fatalf("load failed registry %q: %v", id, err)
		}
		if failed.RefreshStatus != store.RegistryRefreshStatusFailed || failed.RefreshError == "" {
			t.Fatalf("registry %q status = %q, error = %q", id, failed.RefreshStatus, failed.RefreshError)
		}
	}
}

func TestServeReindexUnknownRegistryDoesNotCreateRegistryState(t *testing.T) {
	env := newServeReindexEnv(t)
	r := env.RunAM("serve", "reindex", "--config", "marketplace.yaml", "missing-source")
	if r.ExitCode == 0 || !strings.Contains(r.Combined, `registry "missing-source" not found`) {
		t.Fatalf("unknown registry result = exit %d:\n%s", r.ExitCode, r.Combined)
	}

	metadata := openServeMetadata(t, env)
	defer func() { _ = metadata.Close() }()
	if _, err := metadata.GetMarketplace(t.Context(), "e2e-serve-mp"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Marketplace state error = %v, want %v", err, store.ErrNotFound)
	}
	if _, err := metadata.GetRegistry(t.Context(), "src-serve"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("registry state error = %v, want %v", err, store.ErrNotFound)
	}
}

// An operator adopts catalog settings during a maintenance window with every
// audit field supplied, and retrying with the same idempotency key succeeds.
func TestServeAdoptRecordsMaintenanceThroughTheBinary(t *testing.T) {
	env := newEnv(t)
	env.WriteFile("/workspace/marketplace.yaml", `apiVersion: agent-marketplace.io/marketplace/v1
instance:
  id: e2e-adopt-mp
  name: E2E Adopt Marketplace
  canonical_url: https://example.com
storage:
  metadata:
    driver: sqlite
    dsn: marketplace.db
  blobs:
    driver: filesystem
    path: blobs
acquisition_default: mirror
refresh:
  interval: 1h
policy:
  hidden_content: reject
  license_allowlist: [MIT]
registries:
  - id: src-adopt
    slug: adopt-source
    origin: https://github.com/example/registry.git
    ref: main
    roots:
      - path: .agents
        source_harness: factory
management:
  mode: database
  allowed_origins:
    - https://github.com
`)
	args := []string{"serve", "adopt", "--config", "marketplace.yaml", "--actor", "e2e-operator", "--reason", "E2E maintenance adoption", "--idempotency-key", "e2e-adopt-1", "--confirm-maintenance"}
	for attempt := range 2 {
		adopted := env.RunAM(args...)
		if adopted.ExitCode != 0 || !strings.Contains(adopted.Combined, "revision 1") {
			t.Fatalf("serve adopt attempt %d did not accept revision 1 (exit %d):\n%s", attempt+1, adopted.ExitCode, adopted.Combined)
		}
	}
	if refused := env.RunAM("serve", "adopt", "--config", "marketplace.yaml", "--actor", "e2e-operator", "--reason", "unconfirmed", "--idempotency-key", "e2e-adopt-2"); refused.ExitCode == 0 {
		t.Fatalf("serve adopt ran without --confirm-maintenance:\n%s", refused.Combined)
	}
}
