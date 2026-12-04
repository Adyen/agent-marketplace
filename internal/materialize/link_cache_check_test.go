package materialize

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/harness"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
)

func TestArtifactLinkCheckComparesCacheContent(t *testing.T) {
	for _, change := range []string{"unchanged", "content", "missing", "user-owned"} {
		t.Run(change, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_CACHE_HOME", t.TempDir())
			out, cacheDir := t.TempDir(), filepath.Join(cache.CacheDir(), "compiled")
			artifacts := []artifact.Artifact{{Path: "manifest.json", Bytes: []byte(`{"value":"original"}`), Mode: 0o644}}
			if _, err := materializeArtifactLinkCache(cacheDir, artifacts, false, false); err != nil {
				t.Fatal(err)
			}
			if report, _, err := syncArtifactLinks(out, artifacts, cacheDir, false, false, nil); err != nil || len(report.Written) != 1 {
				t.Fatalf("install control: %+v %v", report, err)
			}
			output := filepath.Join(out, "manifest.json")
			linkInfo, err := os.Lstat(output)
			if err != nil {
				t.Fatal(err)
			}
			cached := filepath.Join(cacheDir, "manifest.json")
			before, mode, mtime := fileSnapshot(t, cached)
			switch change {
			case "content":
				artifacts[0].Bytes = []byte(`{"value":"updated"}`)
			case "missing":
				if err := os.Remove(cached); err != nil {
					t.Fatal(err)
				}
			case "user-owned":
				if err := os.Remove(output); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(output, []byte("handwritten"), 0o644); err != nil {
					t.Fatal(err)
				}
				artifacts[0].Bytes = []byte(`{"value":"updated"}`)
			}
			report, diagnostics, err := syncArtifactLinks(out, artifacts, cacheDir, true, false, nil)
			if err != nil {
				t.Fatal(err)
			}
			wantWritten := 0
			if change == "content" || change == "missing" {
				wantWritten = 1
			}
			if len(report.Written) != wantWritten || len(report.Skipped) != 1-wantWritten {
				t.Fatalf("cache drift classification: %+v", report)
			}
			if change == "user-owned" {
				if !hasDiagCode(diagnostics, "materialize.collision.user-owned") {
					t.Fatalf("user collision lost its diagnostic: %+v", diagnostics)
				}
				if data, err := os.ReadFile(output); err != nil || string(data) != "handwritten" {
					t.Fatalf("user output changed: %q %v", data, err)
				}
			} else {
				assertCommandPruneLinkSnapshot(t, output, cached, linkInfo)
			}
			if change == "missing" {
				if _, err := os.Lstat(cached); !os.IsNotExist(err) {
					t.Fatalf("check repaired missing content: %v", err)
				}
			} else {
				assertFileUnchanged(t, cached, before, mode, mtime)
			}
		})
	}
}

// spec: materialization/preview-retention-does-not-suppress-unrelated-pruning
func TestArtifactLinkSyncKeepsPreviewWhenSupportIsDesired(t *testing.T) {
	for _, dryRun := range []bool{true, false} {
		t.Run(map[bool]string{true: "dry", false: "live"}[dryRun], func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_CACHE_HOME", t.TempDir())
			outDir, cacheDir := t.TempDir(), filepath.Join(cache.CacheDir(), "preview-link-check")
			targets := make(map[string]string)
			for _, name := range []string{"keep", "stale"} {
				rel := filepath.ToSlash(filepath.Join("skills", name))
				target := filepath.Join(cacheDir, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target, []byte(name), 0o600); err != nil {
					t.Fatal(err)
				}
				link := filepath.Join(outDir, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, link); err != nil {
					t.Fatal(err)
				}
				targets[rel] = target
			}
			desired := map[string]bool{"skills/keep": true}
			report, _, err := syncArtifactLinks(outDir, nil, cacheDir, dryRun, true, nil, portableSyncContext{
				desired: desired, supportDesired: map[string]string{"skills/support": filepath.Join(cacheDir, "skills", "support")},
			})
			if err != nil {
				t.Fatalf("syncArtifactLinks: %v", err)
			}
			if !slices.Contains(report.Removed, "skills/stale") || slices.Contains(report.Removed, "skills/keep") {
				t.Fatalf("removed paths = %v, want stale only", report.Removed)
			}
			keepLink := filepath.Join(outDir, "skills", "keep")
			if target, err := os.Readlink(keepLink); err != nil || target != targets["skills/keep"] {
				t.Fatalf("preview link changed: target=%q err=%v", target, err)
			}
			if data, err := os.ReadFile(targets["skills/keep"]); err != nil || string(data) != "keep" {
				t.Fatalf("preview referent changed: %q err=%v", data, err)
			}
			_, staleErr := os.Lstat(filepath.Join(outDir, "skills", "stale"))
			if dryRun && staleErr != nil {
				t.Fatalf("dry run removed stale link: %v", staleErr)
			}
			if !dryRun && !os.IsNotExist(staleErr) {
				t.Fatalf("live prune retained stale link: %v", staleErr)
			}
		})
	}
}

// spec: materialization/preview-retention-does-not-suppress-unrelated-pruning
func TestArtifactLinkPlanRetainsPreviewAndPrunesStaleCache(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	key := outputKey{target: hcc.TargetDevin}
	destinations, err := harness.ResolveDestinations(key.target, false, repo)
	if err != nil || len(destinations) != 1 {
		t.Fatalf("destinations = %+v, err=%v", destinations, err)
	}
	outDir := destinations[0].Root
	boundary := &destinationBoundary{repoRoot: repo, roots: []string{outDir}}
	makeArtifact := func(name, content string) artifact.Artifact {
		return artifact.Artifact{Path: filepath.ToSlash(filepath.Join("agents", name+".md")), Bytes: []byte(content), Mode: 0o644}
	}
	run := func(selected, preview []artifact.Artifact) *Report {
		var previewResult *compilePhaseResult
		if len(preview) > 0 {
			previewResult = &compilePhaseResult{byTarget: map[outputKey]*targetWork{
				key: {artifacts: preview},
			}}
		}
		report := &Report{PerTarget: make(map[hcc.Target]TargetReport)}
		return executeTargetPlans(
			report, key, outDir, destinations, selected, nil, nil, nil,
			false, config.MaterializationModeSymlink, repo, nil,
			nativeHookSupportPublication{}, nil, nil, nil, boundary,
			geminiAggregateCoalescence{}, previewResult,
		)
	}
	selected, keep, stale, missing := makeArtifact("selected", "selected bytes"), makeArtifact("keep", "keep bytes"), makeArtifact("stale", "stale bytes"), makeArtifact("missing", "missing bytes")
	seed := run([]artifact.Artifact{selected, keep, stale}, nil)
	if seed == nil || hasErrorDiagnostics(seed.Diags) {
		t.Fatalf("shared-plan seed = %+v", seed)
	}
	keepLink := filepath.Join(outDir, "agents", "keep.md")
	staleLink := filepath.Join(outDir, "agents", "stale.md")
	missingLink := filepath.Join(outDir, "agents", "missing.md")
	keepTarget, err := os.Readlink(keepLink)
	if err != nil {
		t.Fatal(err)
	}
	missingTarget := filepath.Join(filepath.Dir(keepTarget), "missing.md")
	staleTarget, err := os.Readlink(staleLink)
	if err != nil {
		t.Fatal(err)
	}
	keepInfo, err := os.Lstat(keepLink)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(keepTarget) != filepath.Dir(staleTarget) {
		t.Fatalf("seed artifacts do not share a cache: keep=%q stale=%q", keepTarget, staleTarget)
	}
	if data, err := os.ReadFile(keepLink); err != nil || string(data) != "keep bytes" {
		t.Fatalf("seed keep output = %q, err=%v", data, err)
	}

	report := run([]artifact.Artifact{selected}, []artifact.Artifact{keep, missing})
	if report == nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("preview plan = %+v", report)
	}
	if target, err := os.Readlink(keepLink); err != nil || target != keepTarget {
		t.Fatalf("preview link changed: target=%q err=%v", target, err)
	}
	if after, err := os.Lstat(keepLink); err != nil || !os.SameFile(keepInfo, after) {
		t.Fatalf("preview link identity changed: %v", err)
	}
	if data, err := os.ReadFile(keepLink); err != nil || string(data) != "keep bytes" {
		t.Fatalf("preview output bytes = %q, err=%v", data, err)
	}
	if _, err := os.Lstat(staleLink); !os.IsNotExist(err) {
		t.Fatalf("stale output survived: %v", err)
	}
	if _, err := os.Lstat(staleTarget); !os.IsNotExist(err) {
		t.Fatalf("stale shared-cache artifact survived: %v", err)
	}
	if _, err := os.Lstat(missingLink); !os.IsNotExist(err) {
		t.Fatalf("missing preview was materialized: %v", err)
	}
	if _, err := os.Lstat(missingTarget); !os.IsNotExist(err) {
		t.Fatalf("missing preview cache artifact was created: %v", err)
	}
}

func TestLinkedCacheCheckPreservesCompiledModeNoOp(t *testing.T) {
	root := t.TempDir()
	compiled := filepath.Join(root, "SKILL.md")
	if err := os.WriteFile(compiled, []byte("body"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	before, mode, mtime := fileSnapshot(t, compiled)
	link := skillLink{target: root, artifacts: []artifact.Artifact{{Path: "SKILL.md", Bytes: []byte("body"), Mode: 0o644}}}
	if changed, err := linkedCacheChanged(link); err != nil || changed {
		t.Fatalf("compiled permissions real sync preserves must not cause perpetual drift: %v %v", changed, err)
	}
	assertFileUnchanged(t, compiled, before, mode, mtime)
	link.artifacts[0].Bytes = []byte("updated body")
	if changed, err := linkedCacheChanged(link); err != nil || !changed {
		t.Fatalf("content control did not detect drift: %v %v", changed, err)
	}
}

func TestLinkedCacheCheckErrorsRetainOperationPathAndCause(t *testing.T) {
	for _, failure := range []string{"support-walk", "cache-compare", "support-stat"} {
		t.Run(failure, func(t *testing.T) {
			source, cacheDir := t.TempDir(), filepath.Join(t.TempDir(), "cache")
			if err := os.WriteFile(filepath.Join(source, "reference.txt"), []byte("support"), 0o644); err != nil {
				t.Fatal(err)
			}
			link := skillLink{target: cacheDir, sourceDir: source, artifacts: []artifact.Artifact{{Path: "SKILL.md", Bytes: []byte("body"), Mode: 0o644}}}
			if err := prepareSkillLinkCache(link); err != nil {
				t.Fatal(err)
			}
			compiled := filepath.Join(cacheDir, "SKILL.md")
			before, mode, mtime := fileSnapshot(t, compiled)
			support := filepath.Join(cacheDir, "reference.txt")
			supportBefore, supportMode, supportMtime := fileSnapshot(t, support)
			wantOperation, wantPath := "", cacheDir
			var wantCause error
			mutated := false
			switch failure {
			case "support-walk":
				link.sourceDir = filepath.Join(t.TempDir(), "not-a-directory")
				if err := os.WriteFile(link.sourceDir, []byte("not support"), 0o644); err != nil {
					t.Fatal(err)
				}
				wantOperation, wantCause = "read desired support", fsboundary.ErrUnsafePath
			case "cache-compare":
				if err := os.Link(compiled, filepath.Join(t.TempDir(), "cache-alias")); err != nil {
					t.Fatal(err)
				}
				wantOperation, wantCause = "compare linked cache", fsboundary.ErrUnsafeFile
			case "support-stat":
				wantOperation, wantPath, wantCause = "inspect linked cache support", support, os.ErrNotExist
				logger := slog.Default()
				t.Cleanup(func() { slog.SetDefault(logger) })
				slog.SetDefault(slog.New(sdkStaleReadObserver{
					Handler: slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}),
					mutate: func(phase, path string) {
						if mutated || phase != "sdk-stale-directory" || path != cacheDir {
							return
						}
						mutated = true
						if err := os.Remove(support); err != nil {
							t.Fatal(err)
						}
					},
				}))
			}
			changed, err := linkedCacheChanged(link)
			if changed || !errors.Is(err, wantCause) {
				t.Fatalf("comparison did not retain refusal identity: changed=%t err=%v, want %v", changed, err, wantCause)
			}
			if !strings.Contains(err.Error(), wantOperation) || !strings.Contains(err.Error(), wantPath) {
				t.Fatalf("comparison error lacks operation %q or path %q: %v", wantOperation, wantPath, err)
			}
			assertFileUnchanged(t, compiled, before, mode, mtime)
			if failure == "support-stat" {
				if !mutated {
					t.Fatal("support-stat failure point was not exercised")
				}
				if _, err := os.Lstat(support); !os.IsNotExist(err) {
					t.Fatalf("check repaired removed cache support: %v", err)
				}
			} else {
				assertFileUnchanged(t, support, supportBefore, supportMode, supportMtime)
			}
			if stages, err := filepath.Glob(filepath.Join(filepath.Dir(cacheDir), ".support-staging-*")); err != nil || len(stages) != 0 {
				t.Fatalf("read-only failure left staging: %v %v", stages, err)
			}
		})
	}
}
