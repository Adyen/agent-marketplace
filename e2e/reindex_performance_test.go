package e2e_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/job"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

const (
	reindexBaseline = "3f1e9fa301c28ecd973b96ee8f5a55ff0a6ea467"
	reindexSources  = 10
	skillsPerSource = 1000
	reindexPairs    = 5
	reindexConfig   = "marketplace.yaml"
	reindexEdit     = "This procedure now uses the updated checklist."
)

// spec: marketplace-source-observation/one-edited-skill-in-ten-indexed-registries
func TestReindexPerformance(t *testing.T) {
	if os.Getenv("AM_E2E_REINDEX_PERFORMANCE") != "1" {
		t.Skip("run make reindex-performance")
	}
	env := newEnv(t)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_AUTHOR_DATE", "2025-01-01T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2025-01-01T00:00:00Z")
	t.Setenv("MARKETPLACE_SKILLSPECTOR_ENDPOINT", "")
	t.Logf("baseline=%s git=%s toolchain=%s platform=%s/%s CPUs=%d GOMAXPROCS=%d",
		reindexBaseline, strings.TrimSpace(reindexCommand(t, env, "git", "--version").Stdout),
		runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), runtime.GOMAXPROCS(0))

	baseline := buildReindexBaseline(t, env)
	server := newGitHTTPServer(t, env.repos)
	t.Cleanup(server.Close)
	skills := prepareReindexSources(t, env, server.URL)
	run := func(label, executable string) time.Duration {
		t.Helper()
		result := reindexCommand(t, env, executable, "serve", "reindex", "--config", reindexConfig)
		t.Logf("%s wall=%s\n%s", label, result.WallTime, result.Combined)
		return result.WallTime
	}
	run("cold baseline (seed)", baseline)
	snapshot := t.TempDir()
	copyReindexStores(t, env.workspace, snapshot)
	clear := func() {
		t.Helper()
		for _, name := range []string{"blobs", "marketplace.db", "marketplace.db-shm", "marketplace.db-wal"} {
			if err := os.RemoveAll(filepath.Join(env.workspace, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	restore := func() {
		clear()
		copyReindexStores(t, snapshot, env.workspace)
	}
	bare := filepath.Join(env.repos, "registry-00.git")
	oldCommit := strings.TrimSpace(reindexCommand(t, env, "git", "--git-dir", bare, "rev-parse", "main").Stdout)
	reindexCommand(t, env, "git", "clone", bare, "edit")
	edited := Skill{Name: "skill-00-0000"}
	env.WriteFile("/workspace/edit/"+edited.SkillPath(), edited.SkillFile()+skills[edited.Name]+reindexEdit+"\n")
	commitReindexFixture(t, env, "edit", "Edit one skill body")
	reindexCommand(t, env, "git", "-C", "edit", "push", "origin", "main")
	newCommit := strings.TrimSpace(reindexCommand(t, env, "git", "--git-dir", bare, "rev-parse", "main").Stdout)
	runStart := time.Now()
	minimum := 1e9
	for pair := range reindexPairs {
		executables := [2]string{baseline, env.binary}
		labels := [2]string{"baseline", "candidate"}
		var times [2]time.Duration
		var outputs [2]map[string]reindexPublication
		for i := range executables {
			side := (i + pair) % len(executables)
			restore()
			started := time.Now()
			times[side] = run(fmt.Sprintf("pair %d %s", pair+1, labels[side]), executables[side])
			outputs[side] = readReindexPublication(t, env, skills, edited.Name, newCommit, started)
		}
		for name, want := range outputs[0] {
			if got := outputs[1][name]; got != want {
				t.Fatalf("pair %d publication differs for %s: got %+v, want %+v", pair+1, name, got, want)
			}
		}
		speedup := float64(times[0]) / float64(times[1])
		minimum = min(minimum, speedup)
		t.Logf("pair %d: baseline=%s candidate=%s speedup=%.3fx; %d publications and downloads match",
			pair+1, times[0], times[1], speedup, len(outputs[0]))
		if limit := times[0] * 5 / 6; times[1] > limit {
			t.Errorf("pair %d missed 1.2x target: candidate=%s target<=%s", pair+1, times[1], limit)
		}
	}
	t.Logf("minimum speedup across %d pairs: %.3fx (trials and comparisons took %s)", reindexPairs, minimum, time.Since(runStart))
	reindexCommand(t, env, "git", "--git-dir", bare, "update-ref", "refs/heads/main", oldCommit, newCommit)
	restore()
	run("unchanged baseline", baseline)
	restore()
	run("unchanged candidate", env.binary)
	clear()
	run("cold candidate", env.binary)
}

func reindexCommand(t *testing.T, env *Env, args ...string) ExecResult {
	t.Helper()
	result := env.execWithin(15*time.Minute, args...)
	if result.ExitCode != 0 {
		t.Fatalf("%q exited %d after %s:\n%s", args, result.ExitCode, result.WallTime, result.Combined)
	}
	return result
}

func buildReindexBaseline(t *testing.T, env *Env) string {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	baselineRoot := t.TempDir()
	archive := filepath.Join(t.TempDir(), "baseline.tar")
	reindexCommand(t, env, "git", "-C", root, "archive", "-o", archive, reindexBaseline)
	reindexCommand(t, env, "tar", "-xf", archive, "-C", baselineRoot)
	baseline := filepath.Join(t.TempDir(), "agent-marketplace")
	if err := buildE2EBinary(baselineRoot, baseline); err != nil {
		t.Fatal(err)
	}
	return baseline
}

func prepareReindexSources(t *testing.T, env *Env, origin string) map[string]string {
	t.Helper()
	config, _, _ := strings.Cut(publicGateConfig(origin, "", filepath.Join(env.workspace, "marketplace.db"),
		filepath.Join(env.workspace, "blobs"), "127.0.0.1:8080", "127.0.0.1:8081"), "registries:\n")
	config += "catalog_projection:\n  enabled: true\nregistries:\n"
	sourceBodies := make(map[string]string, reindexSources*skillsPerSource)
	for src := range reindexSources {
		registry := fmt.Sprintf("registry-%02d", src)
		work := filepath.Join(env.repos, registry)
		reindexCommand(t, env, "git", "init", "--initial-branch=main", work)
		for i := range skillsPerSource {
			skill := Skill{Name: fmt.Sprintf("skill-%02d-%04d", src, i)}
			body := fmt.Sprintf("\nFollow checklist %d before task %d.\n", (i*23+src)%133, i)
			sourceBodies[skill.Name] = body
			env.WriteFile("/repos/"+registry+"/"+skill.SkillPath(), skill.SkillFile()+body)
		}
		commitReindexFixture(t, env, work, "Seed skills")
		reindexCommand(t, env, "git", "clone", "--bare", work, work+".git")
		config += fmt.Sprintf(`  - id: %[1]s
    slug: %[1]s
    origin: %[2]s/%[1]s.git
    ref: main
    license: MIT
    roots:
      - path: .
        source_harness: claude
`, registry, origin)
	}
	env.WriteFile("/workspace/"+reindexConfig, config)
	return sourceBodies
}

func commitReindexFixture(t *testing.T, env *Env, work, message string) {
	t.Helper()
	reindexCommand(t, env, "git", "-C", work, "add", ".")
	reindexCommand(t, env, "git", "-C", work, "-c", "user.name=Performance Fixture",
		"-c", "user.email=fixture@example.invalid", "commit", "-qm", message)
}

func copyReindexStores(t *testing.T, source, dest string) {
	t.Helper()
	if err := os.CopyFS(filepath.Join(dest, "blobs"), os.DirFS(filepath.Join(source, "blobs"))); err != nil {
		t.Fatal(err)
	}
	db := "marketplace.db"
	data, err := os.ReadFile(filepath.Join(source, db))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, db), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(source, db+"-wal")); !os.IsNotExist(err) {
		t.Fatalf("expected closed, checkpointed catalog; WAL stat error = %v", err)
	}
}

type reindexPublication struct {
	slug          string
	revision      store.ResourceRevision
	occurrence    store.ResourceOccurrence
	source        store.CatalogProjectionSource
	archiveSHA256 [sha256.Size]byte
}

func readReindexPublication(t *testing.T, env *Env, skills map[string]string, editedName, commit string, started time.Time) map[string]reindexPublication {
	t.Helper()
	cfg, meta, blobs := openPublicGateStores(t, filepath.Join(env.workspace, reindexConfig))
	defer func() {
		if err := meta.Close(); err != nil {
			t.Error(err)
		}
	}()
	for _, registry := range cfg.Registries {
		obs, err := meta.GetRegistryObservation(t.Context(), store.RegistryID(registry.ID))
		if err != nil || obs.LastSuccessfulIndexAt.Before(started) {
			t.Fatalf("registry %s did not finish a fresh refresh: %+v, %v", registry.ID, obs, err)
		}
		refresh, err := meta.GetJob(t.Context(), obs.ActiveRefreshJobID)
		if err != nil || refresh.Status != job.Completed {
			t.Fatalf("registry %s refresh status = %s: %v", registry.ID, refresh.Status, err)
		}
	}
	handler := mpapi.NewServer(cfg, meta, blobs).PublicHandler()
	result := make(map[string]reindexPublication, len(skills))
	request := store.CatalogProjectionPageRequest{Marketplace: store.MarketplaceID(cfg.Instance.ID), Limit: 500}
	for {
		page, err := meta.ReadCatalogProjectionPage(t.Context(), request)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range page.Resources {
			name := entry.Coordinate.Name
			body, ok := skills[name]
			_, duplicate := result[name]
			if !ok || duplicate || entry.Coordinate.Kind != "skill" ||
				entry.Coordinate.Registry != store.RegistryID("registry-"+name[6:8]) ||
				entry.Availability != store.CatalogAvailabilityAvailable || entry.Source == nil {
				t.Fatalf("unexpected catalog entry: %+v", entry.ResourceRevision)
			}
			if name == editedName {
				body += reindexEdit + "\n"
				if entry.Source.Commit != commit {
					t.Fatalf("edited skill did not expose commit %s: %+v", commit, entry.Source)
				}
			}
			raw, err := blobs.Get(t.Context(), entry.ArchiveDigest)
			if err != nil {
				t.Fatalf("read archive %s for skill %s: %v", entry.ArchiveDigest, name, err)
			}
			if name == editedName {
				path := "/api/v1/artifacts/" + strings.Replace(string(entry.ArchiveDigest), ":", "/", 1)
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
				if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), raw) {
					t.Fatalf("edited skill %s download does not match the published archive (status %d)", name, rec.Code)
				}
			}
			placeholder, err := blobs.Get(t.Context(), store.PlaceholderArchiveKey(entry.ArchiveDigest))
			if err != nil {
				t.Fatalf("read placeholder for skill %s: %v", name, err)
			}
			verified, err := hccartifact.VerifyPlaceholderArchive(placeholder, string(entry.ArchiveDigest))
			if err != nil {
				t.Fatalf("verify placeholder for skill %s: %v", name, err)
			}
			artifact, err := hccartifact.VerifyFinalAgainstPlaceholder(raw, verified)
			if err != nil {
				t.Fatalf("decode skill %s archive: %v", name, err)
			}
			var skill struct{ Body string }
			want := "# " + name + "\n\n" + strings.TrimSpace(body)
			if err := json.Unmarshal(artifact.Payload, &skill); err != nil || strings.TrimSpace(skill.Body) != want {
				t.Fatalf("skill %s archive body = %q, want %q: %v", name, skill.Body, want, err)
			}
			result[name] = reindexPublication{
				entry.RegistrySlug, entry.ResourceRevision, entry.Occurrence, *entry.Source, sha256.Sum256(raw),
			}
		}
		if page.Next == nil {
			break
		}
		if len(page.Resources) == 0 || len(result) >= len(skills) {
			t.Fatal("catalog pagination did not complete")
		}
		request.After = page.Next
	}
	if len(result) != len(skills) {
		t.Fatalf("read %d catalog entries, want %d", len(result), len(skills))
	}
	return result
}
