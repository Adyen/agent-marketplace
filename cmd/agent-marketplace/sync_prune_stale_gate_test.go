package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSyncPruneStaleStrictModePrunesTheSelectionsItPromoted pins a deliberate
// consequence of gating on catalog trust: --strict turns the very stale
// selections that --prune-stale exists to remove into hard errors, and those
// promoted errors are NOT evidence of an unreadable catalog. Asking for both
// flags therefore prunes and then re-syncs clean, instead of the old behavior
// where --strict's own promotion suppressed the fix it was complaining about.
func TestSyncPruneStaleStrictModePrunesTheSelectionsItPromoted(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("XDG_STATE_HOME", filepath.Join(homeDir, "state"))

	origin, working := createBareRepoWithWorkingClone(t, "strict-prune.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle", nil)
	commitAndPushAll(t, working, "Add skill")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	writeConfig(t, configPath, `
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

	output, err := executeCommand("sync", "--strict", "--prune-stale")
	if !strings.Contains(output, `pruned stale skill "deleted-skill"`) {
		t.Fatalf("--strict must not suppress the prune it asked for; output:\n%s", output)
	}
	if err != nil {
		t.Errorf("re-sync after the prune has nothing left to promote: %v\noutput:\n%s", err, output)
	}
	configData, readErr := os.ReadFile(configPath)
	if readErr != nil {
		t.Fatalf("read config: %v", readErr)
	}
	for _, line := range strings.Split(string(configData), "\n") {
		if strings.TrimSpace(line) == "- skill/deleted-skill" {
			t.Errorf("stale selection survived:\n%s", configData)
		}
	}
}
