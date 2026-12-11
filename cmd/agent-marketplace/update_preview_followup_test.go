package main

import (
	"github.com/Adyen/agent-marketplace/internal/config"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// spec: update-preview/live-sources-are-not-mistaken-for-unchanged-versioned-resources
func TestUpdatePreviewUnlockedOrganizationDoesNotBorrowWritableLock(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	origin, _, _, _ := previewTestSetup(t)
	orgPath := filepath.Join(t.TempDir(), "config.yaml")
	writeConfig(t, orgPath, "apiVersion: agent-marketplace/v4\nsources:\n  shared:\n    git: file://"+origin+"\n    ref: main\nresources:\n  shared:\n    include: [skill/vm-lifecycle]\n")
	config.SetTestOrganizationConfigPath(t, orgPath)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(orgPath), "lock.yaml")); !os.IsNotExist(err) {
		t.Fatalf("expected intentionally absent organization lock: %v", err)
	}
	output, err := updateDryRun(t)
	if err != nil {
		t.Fatalf("preview: %v\n%s", err, output)
	}
	_, live, ok := strings.Cut(output, "Sources with no historical locked comparison")
	if !ok || !strings.Contains(live, `organization "file://`+origin+`"`) {
		t.Errorf("unlocked organization source borrowed another layer's revision:\n%s", output)
	}
}

// spec: update-preview/initial-acquisition-is-previewed-without-creating-writable-roots
func TestUpdatePreviewAcquiresNewSourceInLockedLayer(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	origin, _, repo, configPath := previewTestSetup(t)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}
	secondOrigin, secondWorking := createBareRepoWithWorkingClone(t, "new-source.git")
	writeSkill(t, secondWorking, "new-source-skill", "New source initial content", nil)
	commitAndPushAll(t, secondWorking, "seed newly configured source")
	writeConfig(t, configPath, "apiVersion: agent-marketplace/v4\nsources:\n  existing:\n    git: file://"+origin+"\n    ref: main\n  added:\n    git: file://"+secondOrigin+"\n    ref: main\nresources:\n  existing:\n    include: [skill/vm-lifecycle]\n  added:\n    include: [skill/new-source-skill]\n")
	before := snapshotConsumerTree(t, repo)
	for _, args := range [][]string{nil, {"--include-diff"}} {
		output, err := updateDryRun(t, args...)
		if err != nil {
			t.Fatalf("preview of new source in locked layer: %v\n%s", err, output)
		}
		for _, want := range []string{"initial acquisition", `skill "new-source-skill"`, "added"} {
			if !strings.Contains(output, want) {
				t.Errorf("initial acquisition missing %q:\n%s", want, output)
			}
		}
		assertTreesIdentical(t, "new-source preview", before, snapshotConsumerTree(t, repo))
	}
	if output, err := executeCommand("update", "--include-diff"); err != nil {
		t.Fatalf("apply new-source acquisition: %v\n%s", err, output)
	}
	if len(readLockDocument(t, filepath.Join(repo, ".agents", "lock.yaml")).Registries) != 2 {
		t.Error("applying update did not lock both sources")
	}
	installed := string(readRequiredFile(t, filepath.Join(repo, ".factory", "skills", "new-source-skill", "SKILL.md")))
	if !strings.Contains(installed, "New source initial content") {
		t.Error("applying update did not materialize the new source")
	}
}

// spec: update-output/terminal-controls-and-locator-credentials-are-not-emitted-unsafely
func TestUpdateDiffNeutralizesBodyControls(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	_, working, _, _ := previewTestSetup(t)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}
	writeFile(t, filepath.Join(working, "skills", "vm-lifecycle", "SKILL.md"),
		"---\nname: vm-lifecycle\ndescription: safe review\n---\n\nReadable review \x1b]52;c;body-control-marker\x07\n")
	commitAndPushAll(t, working, "add untrusted body controls")
	for _, args := range [][]string{{"update", "--dry-run", "--include-diff"}, {"update", "--include-diff"}} {
		output, err := executeCommand(args...)
		if err != nil {
			t.Fatalf("controlled body review: %v; output %q", err, output)
		}
		for _, want := range []string{`Readable review \u001b]52;c;body-control-marker\u0007`, "@@"} {
			if !strings.Contains(output, want) {
				t.Errorf("review missing %q: %q", want, output)
			}
		}
		if strings.ContainsAny(output, "\x1b\x07") {
			t.Errorf("review emitted executable terminal controls: %q", output)
		}
	}
}
