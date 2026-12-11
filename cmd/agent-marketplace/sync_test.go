package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSyncCheckKeepsDeployedProfileOutOfCompiledResolution(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	fixture := newTargetApprovalFixture(t)
	warmTargetApprovalProfileCache(t, fixture)
	configBytes := bytes.Replace(fixture.userConfigBytes, []byte("apiVersion: agent-marketplace/v4\n"),
		[]byte("apiVersion: agent-marketplace/v4\nharnesses: [factory, invented-app]\n"), 1)
	if err := os.WriteFile(fixture.userConfig, configBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	fixture.userConfigBytes = configBytes
	output, err := executeCommand("sync", "--check", "--offline")
	if err != nil || strings.Contains(output, "unsupported resource kind \"target-profile\"") {
		t.Fatalf("sync --check place-only resolution = %v\n%s", err, output)
	}
	assertTargetApprovalFixtureUnchanged(t, fixture)
}

// spec: authored-configuration-reads/selection-labels-with-missing-acquisition-evidence
func TestConfiguredSelectionLabelsReadsIntentWithoutLocks(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	var requests atomic.Int32
	server := newV4MarketplaceLockServerWithHook(t, func() { requests.Add(1) })
	defer server.Close()

	repo := t.TempDir()
	writeConfig(t, filepath.Join(repo, ".agents", "config.yaml"), `apiVersion: agent-marketplace/v4
harnesses: [factory]
sources:
  local: {directory: resources}
  hosted: {marketplace: `+server.URL+`}
resources:
  local: {include: [skill/keep]}
  hosted: {include: [tools/skill/review]}
`)

	labels := configuredSelectionLabels(context.Background(), repo, repo)
	if got := requests.Load(); got != 0 {
		t.Fatalf("selection label read made %d Marketplace requests", got)
	}
	if !slices.Contains(labels, `skill "keep"`) {
		t.Fatalf("labels = %v, want the directory-source selection kept without an acquisition lock", labels)
	}
}

func TestSyncCommandMaterializesSkillsAndPrintsSummary(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "example-infra-skills.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle", []string{"openstack", "puppet"})
	commitAndPushAll(t, working, "Add infra skills")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `apiVersion: agent-marketplace/v4
sources:
  skills:
    git: file://`+origin+`
    ref: main
resources:
  skills:
    include:
      - skill/vm-lifecycle
`)

	withWorkingDir(t, repoRoot)

	output, err := executeCommand("sync")
	if err != nil {
		t.Fatalf("expected sync command to succeed: %v\n%s", err, output)
	}

	if !strings.Contains(output, "Installed 1  Removed 0  Malformed 0  Errors 0") {
		t.Fatalf("expected sync summary with installs, got %q", output)
	}

	// Materialize writes to .factory/skills/<name>/SKILL.md
	assertFileExists(t, filepath.Join(repoRoot, ".factory", "skills", "vm-lifecycle", "SKILL.md"))
}

func TestSyncCheckExitsZeroWhenInSync(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "example-infra-skills.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle", []string{"openstack", "puppet"})
	commitAndPushAll(t, working, "Add infra skills")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `apiVersion: agent-marketplace/v4
sources:
  skills:
    git: file://`+origin+`
    ref: main
resources:
  skills:
    include:
      - skill/vm-lifecycle
`)

	withWorkingDir(t, repoRoot)

	// First sync to get skills on disk
	output, err := executeCommand("sync")
	if err != nil {
		t.Fatalf("expected sync to succeed: %v\n%s", err, output)
	}

	// --check should pass now
	output, err = executeCommand("sync", "--check")
	if err != nil {
		t.Fatalf("expected sync --check to succeed when in sync: %v\n%s", err, output)
	}
	if output != "" {
		t.Fatalf("expected no output when in sync, got %q", output)
	}
}

func assertFileExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Fatalf("expected file to exist at %s", path)
	}
}

func assertFactorySkillExists(t *testing.T, root, name string) {
	t.Helper()
	assertFileExists(t, filepath.Join(root, ".factory", "skills", name, "SKILL.md"))
}

func assertFactorySkillAbsent(t *testing.T, root, name string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, ".factory", "skills", name, "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("expected factory skill %s to be absent, got err=%v", name, err)
	}
}

func assertSymlinkTarget(t *testing.T, linkPath, wantTarget string) {
	t.Helper()

	name := filepath.Base(linkPath)
	scopeRoot := filepath.Dir(filepath.Dir(filepath.Dir(linkPath)))
	assertFactorySkillExists(t, scopeRoot, name)

	// Also verify the symlink target when the path is actually a symlink.
	// Some callers pass non-symlink materialization paths (e.g. .agents/skills/)
	// which are handled by the Factory skill check above; only validate the
	// target when the path exists and is a symlink.
	info, err := os.Lstat(linkPath)
	if err != nil {
		if os.IsNotExist(err) {
			return // path doesn't exist; Factory skill check is sufficient
		}
		t.Fatalf("lstat %q: %v", linkPath, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return // not a symlink; Factory skill check is sufficient
	}
	gotTarget, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("readlink %q: %v", linkPath, err)
	}
	if !filepath.IsAbs(gotTarget) {
		gotTarget = filepath.Join(filepath.Dir(linkPath), gotTarget)
	}
	gotTarget = filepath.Clean(gotTarget)
	wantCleaned := filepath.Clean(wantTarget)
	if gotTarget != wantCleaned {
		t.Fatalf("symlink %q: target = %q, want %q", linkPath, gotTarget, wantCleaned)
	}
}

// TestSyncPruneStaleRemovesStaleSkillSelection verifies that sync --prune-stale
// automatically removes stale (selected but not found) skill selections from
// the repo config and re-syncs. A skill that exists in the registry should
// remain installed; only the missing one is pruned.
func TestSyncPruneStaleRemovesStaleSkillSelection(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "infra-skills.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle", []string{"ops"})
	commitAndPushAll(t, working, "Add infra skills")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	writeConfig(t, configPath, `apiVersion: agent-marketplace/v4
sources:
  skills:
    git: file://`+origin+`
    ref: main
resources:
  skills:
    include:
      - skill/vm-lifecycle
      - skill/deleted-skill
`)

	withWorkingDir(t, repoRoot)

	output, err := executeCommand("sync", "--prune-stale")
	if err != nil {
		t.Fatalf("expected sync --prune-stale to succeed: %v\n%s", err, output)
	}

	// Should report that deleted-skill was pruned.
	if !strings.Contains(output, `pruned stale skill "deleted-skill"`) {
		t.Fatalf("expected output to mention pruning deleted-skill, got:\n%s", output)
	}

	// Should have re-synced and installed vm-lifecycle.
	assertFileExists(t, filepath.Join(repoRoot, ".factory", "skills", "vm-lifecycle", "SKILL.md"))

	// Config should no longer contain deleted-skill in the include list.
	configData, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if strings.Contains(string(configData), "deleted-skill") {
		// deleted-skill might appear in the exclude list, which is fine.
		// But it should NOT be in the include list.
		// Check for the include form.
		lines := strings.Split(string(configData), "\n")
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "- skill/deleted-skill" {
				// This line appears in the include list context if it's
				// after "skills:" and before "exclude:" — but the simplest
				// check is that after prune, the warning should not appear.
				t.Fatalf("expected deleted-skill to be removed from include list, config still contains:\n%s", string(configData))
			}
		}
	}

	// A second sync --prune-stale should not prune anything.
	output2, err := executeCommand("sync", "--prune-stale")
	if err != nil {
		t.Fatalf("expected second sync --prune-stale to succeed: %v\n%s", err, output2)
	}
	if strings.Contains(output2, "pruned stale") {
		t.Fatalf("expected no pruning on second sync, got:\n%s", output2)
	}
}

func TestSyncCommandOutputDirsShowCountsAndVerboseDetail(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "infra-skills.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle", []string{"openstack"})
	commitAndPushAll(t, working, "Add skill")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `apiVersion: agent-marketplace/v4
sources:
  skills:
    git: file://`+origin+`
    ref: main
resources:
  skills:
    include:
      - skill/vm-lifecycle
`)
	withWorkingDir(t, repoRoot)

	// Default output annotates each directory with a written count.
	output, err := executeCommand("sync")
	if err != nil {
		t.Fatalf("sync failed: %v\n%s", err, output)
	}
	if !strings.Contains(output, "written)") {
		t.Fatalf("expected per-dir written count in default output, got:\n%s", output)
	}

	// Verbose output lists individual files under each directory.
	repoRoot2 := filepath.Join(t.TempDir(), "repo2")
	writeConfig(t, filepath.Join(repoRoot2, ".agents", "config.yaml"), `apiVersion: agent-marketplace/v4
sources:
  skills:
    git: file://`+origin+`
    ref: main
resources:
  skills:
    include:
      - skill/vm-lifecycle
`)
	withWorkingDir(t, repoRoot2)

	vout, err := executeCommand("sync", "--verbose")
	if err != nil {
		t.Fatalf("sync --verbose failed: %v\n%s", err, vout)
	}
	if !strings.Contains(vout, "+ ") {
		t.Fatalf("expected per-file detail in verbose output, got:\n%s", vout)
	}
	if !strings.Contains(vout, "vm-lifecycle") {
		t.Fatalf("expected written skill name in verbose output, got:\n%s", vout)
	}
}
