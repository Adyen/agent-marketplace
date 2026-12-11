package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lockedPluginExportFixture(t *testing.T, skill string, withHook bool, configure ...func(string)) (root string, run func(...string) (string, error)) {
	t.Helper()
	root = pluginLockFixture(t)
	origin, working := createBareRepoWithWorkingClone(t, "plugin-export.git")
	writeCatalogRepo(t, working, "")
	pluginDir := filepath.Join(working, "plugins", "local-kit")
	if skill != "" {
		writeFile(t, filepath.Join(pluginDir, "skills", "local-skill", "SKILL.md"), skill)
	}
	if withHook {
		writeFile(t, filepath.Join(pluginDir, "hooks", "hooks.json"),
			`{"PreToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"echo check"}]}]}`)
	}
	for _, configurePackage := range configure {
		configurePackage(pluginDir)
	}
	commitAndPushAll(t, working, "seed export plugin")

	repo := filepath.Join(root, "repo")
	writeConfig(t, filepath.Join(repo, ".agents", "config.yaml"),
		"apiVersion: agent-marketplace/v4\nmaterialization: {mode: file}\nsources:\n  team: {git: file://"+
			filepath.ToSlash(origin)+", ref: main, format: claude-marketplace}\nresources:\n  team:\n    - plugin/local-kit\n")
	withWorkingDir(t, repo)
	run = func(args ...string) (string, error) { return executeCommand(args...) }
	if output, err := run("sync", "--no-backup"); err != nil {
		t.Fatalf("lock export fixture plugin: %v\n%s", err, output)
	}
	return root, run
}

// spec: plugin-portable-format/export-with-a-loss-writes-nothing
func TestExportPluginLossDefaultLeavesOutputAbsent(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	root, run := lockedPluginExportFixture(t, "", true)
	out := filepath.Join(root, "exported")
	output, err := run("export", "plugin/local-kit", "--format", "agent-plugin", "--out", out)
	if err == nil || !strings.Contains(output+err.Error(), "plugin.export.loss") {
		t.Fatalf("lossy export error = %v\n%s", err, output)
	}
	if !strings.Contains(output, "LOSS:") || strings.Contains(output, "OMITTED:") {
		t.Fatalf("failed export used incorrect loss wording: %s", output)
	}
	if _, statErr := os.Lstat(out); !os.IsNotExist(statErr) {
		t.Fatalf("failed export left --out present: %v", statErr)
	}
	assertNoExportStaging(t, root)
}

// spec: plugin-portable-format/allow-loss-export-omits-and-reports-non-security-members
func TestExportPluginAllowsLossAndReportsOmittedHook(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	root, run := lockedPluginExportFixture(t, "", true)
	out := filepath.Join(root, "exported")
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}
	output, err := run("export", "plugin/local-kit", "--format", "agent-plugin", "--out", out, "--allow-loss")
	if err != nil {
		t.Fatalf("allow-loss export: %v\n%s", err, output)
	}
	if !strings.Contains(output, "OMITTED:") || strings.Contains(output, "LOSS:") ||
		!strings.Contains(output, "hook") || !strings.Contains(output, "PreToolUse") {
		t.Fatalf("omitted hook was not reported: %s", output)
	}
	if _, err := os.Stat(filepath.Join(out, "plugin.json")); err != nil {
		t.Fatalf("exported manifest missing: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(out, "hooks", "hooks.json")); !os.IsNotExist(err) {
		t.Fatalf("omitted hook definition remains in package: %v", err)
	}
	assertNoExportStaging(t, root)
}

func assertNoExportStaging(t *testing.T, parent string) {
	t.Helper()
	staging, err := filepath.Glob(filepath.Join(parent, ".agent-marketplace-export-*"))
	if err != nil || len(staging) != 0 {
		t.Fatalf("export staging residue = %v, %v", staging, err)
	}
}

// spec: plugin-portable-format/allow-loss-cannot-drop-a-restriction
func TestExportPluginAllowLossCannotDropSkillRestriction(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	skill := "---\nname: local-skill\ndescription: Local skill\ntriggers: [user]\n---\nBody\n"
	root, run := lockedPluginExportFixture(t, skill, false)
	out := filepath.Join(root, "exported")
	output, err := run("export", "plugin/local-kit", "--format", "agent-plugin", "--out", out, "--allow-loss")
	if err == nil || !strings.Contains(output+err.Error(), "plugin.export.restriction") {
		t.Fatalf("restriction was dropped: %v\n%s", err, output)
	}
	if _, statErr := os.Lstat(out); !os.IsNotExist(statErr) {
		t.Fatalf("restriction refusal left --out present: %v", statErr)
	}
}

// spec: plugin-portable-format/export-into-a-non-empty-directory-is-refused
func TestExportPluginRefusesNonEmptyOutputDirectory(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	root, run := lockedPluginExportFixture(t, "", false)
	out := filepath.Join(root, "existing")
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(out, "keep.txt")
	writeFile(t, sentinel, "unchanged")
	output, err := run("export", "plugin/local-kit", "--format", "agent-plugin", "--out", out)
	if err == nil || !strings.Contains(output+err.Error(), "plugin.export.out-not-empty") {
		t.Fatalf("non-empty output error = %v\n%s", err, output)
	}
	got, readErr := os.ReadFile(sentinel)
	if readErr != nil || string(got) != "unchanged" {
		t.Fatalf("non-empty output was changed: %q, %v", got, readErr)
	}
}
