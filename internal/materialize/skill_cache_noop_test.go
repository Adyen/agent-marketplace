package materialize

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

type cacheEntryState struct {
	inode uint64
	mtime time.Time
	mode  os.FileMode
}

// snapshotCacheTree records every entry below root, after pinning modification
// times to a fixed past instant so any later rewrite is observable.
func snapshotCacheTree(t *testing.T, root string, pin bool) map[string]cacheEntryState {
	t.Helper()
	past := time.Unix(1_000_000_000, 0)
	states := make(map[string]cacheEntryState)
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if pin && info.Mode().IsRegular() {
			if err := os.Chtimes(path, past, past); err != nil {
				return err
			}
			if info, err = os.Lstat(path); err != nil {
				return err
			}
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		states[filepath.ToSlash(rel)] = cacheEntryState{inode: info.Sys().(*syscall.Stat_t).Ino, mtime: info.ModTime(), mode: info.Mode()}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return states
}

func writeSkillCacheSource(t *testing.T, dir string) {
	t.Helper()
	for rel, content := range map[string]string{
		"SKILL.md":                  "source skill",
		"scripts/run.sh":            "#!/bin/sh\necho run\n",
		"references/deep/guide.md":  "guide",
		"references/deep/table.csv": "a,b\n",
	} {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if filepath.Ext(rel) == ".sh" {
			mode = 0o755
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
}

func countSupportStages(t *testing.T) *int {
	t.Helper()
	stages := 0
	supportStageCopyHook = func(string) { stages++ }
	t.Cleanup(func() { supportStageCopyHook = nil })
	return &stages
}

func assertCacheMatchesDesired(t *testing.T, link skillLink, cacheDir string) {
	t.Helper()
	desired, err := portableSkillVirtualDigest(link)
	if err != nil {
		t.Fatalf("desired digest: %v", err)
	}
	actual, err := portablePathDigest(cacheDir)
	if err != nil || actual != desired {
		t.Fatalf("cache tree %q differs from desired %q: %v", actual, desired, err)
	}
}

// spec: materialization/unchanged-skill-cache-support-repeats-without-mutation
func TestPrepareSkillLinkCacheRepeatsUnchangedSupportWithoutMutation(t *testing.T) {
	sourceDir, cacheDir := t.TempDir(), t.TempDir()
	writeSkillCacheSource(t, sourceDir)
	link := skillLink{sourceDir: sourceDir, cacheDir: cacheDir, artifacts: []artifact.Artifact{{Path: "SKILL.md", Bytes: []byte("compiled skill")}}}
	stages := countSupportStages(t)
	if err := prepareSkillLinkCache(link); err != nil {
		t.Fatalf("initial preparation: %v", err)
	}
	if *stages != 1 {
		t.Fatalf("initial preparation staged support %d times, want 1", *stages)
	}
	before := snapshotCacheTree(t, cacheDir, true)
	if len(before) != 8 {
		t.Fatalf("prepared cache entries = %v, want root, SKILL.md, three directories and three support files", before)
	}

	if err := prepareSkillLinkCache(link); err != nil {
		t.Fatalf("unchanged preparation: %v", err)
	}
	if *stages != 1 {
		t.Fatalf("unchanged preparation staged support again (%d stages)", *stages)
	}
	after := snapshotCacheTree(t, cacheDir, false)
	if len(after) != len(before) {
		t.Fatalf("unchanged preparation changed cache membership: before=%v after=%v", before, after)
	}
	for rel, state := range before {
		if after[rel] != state {
			t.Errorf("unchanged preparation changed %s: before=%+v after=%+v", rel, state, after[rel])
		}
	}
	assertCacheMatchesDesired(t, link, cacheDir)

	// Positive control: a real source change still reaches the cache.
	if err := os.WriteFile(filepath.Join(sourceDir, "references", "deep", "guide.md"), []byte("updated guide"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := prepareSkillLinkCache(link); err != nil {
		t.Fatalf("changed preparation: %v", err)
	}
	if *stages != 2 {
		t.Fatalf("changed source did not stage support (%d stages)", *stages)
	}
	if got, err := os.ReadFile(filepath.Join(cacheDir, "references", "deep", "guide.md")); err != nil || string(got) != "updated guide" {
		t.Fatalf("changed support = %q, %v", got, err)
	}
	assertCacheMatchesDesired(t, link, cacheDir)
}

// spec: materialization/skill-cache-preparation-reconciles-support-drift
func TestPrepareSkillLinkCacheRequiresDeclaredSupportFromCapturedWalk(t *testing.T) {
	sourceDir, cacheDir := t.TempDir(), t.TempDir()
	writeSkillCacheSource(t, sourceDir)
	// The support walk never copies VCS internals, so this declared file exists
	// on disk but can never reach the cache.
	mustWrite(t, filepath.Join(sourceDir, "scripts", ".git", "config"), "internal", 0o644)
	link := skillLink{sourceDir: sourceDir, cacheDir: cacheDir, artifacts: []artifact.Artifact{{Path: "SKILL.md", Bytes: []byte("compiled skill")}}}
	stages := countSupportStages(t)
	if err := prepareSkillLinkCache(link); err != nil {
		t.Fatalf("initial preparation: %v", err)
	}
	before, err := portablePathDigest(cacheDir)
	if err != nil {
		t.Fatal(err)
	}

	declared := link
	declared.declaredSupport = []string{"scripts/run.sh", "scripts/.git/config"}
	if err := prepareSkillLinkCache(declared); err == nil {
		t.Fatal("declared support that the captured walk never copies must refuse like full preparation")
	}
	if after, err := portablePathDigest(cacheDir); err != nil || after != before {
		t.Fatalf("refused preparation changed the installed cache: %v", err)
	}

	// Control: declared support the walk does copy keeps the unchanged no-op.
	declared.declaredSupport = []string{"scripts/run.sh", "references/deep/guide.md"}
	staged := *stages
	if err := prepareSkillLinkCache(declared); err != nil {
		t.Fatalf("unchanged preparation with walked declared support: %v", err)
	}
	if *stages != staged {
		t.Fatalf("unchanged preparation with walked declared support staged again (%d -> %d)", staged, *stages)
	}
}

func mustWrite(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	mustChmod(t, path, mode)
}

func mustChmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}
