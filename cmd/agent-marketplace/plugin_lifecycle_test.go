package main

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/processstart"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectPluginReportsPackageDetailsWithoutWriting(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	repo, run := pluginCommandFixture(t, "    - plugin/review-kit\n")
	root := filepath.Dir(repo)
	pluginDir := filepath.Join(root, "marketplace", "plugins", "review-kit")
	writeFile(t, filepath.Join(pluginDir, ".claude-plugin", "plugin.json"),
		`{"name":"review-kit","description":"Review workflows","version":"2.1.0","dependencies":["base-kit"]}`)
	addUnmappableDevinHook(t, pluginDir)
	writeFile(t, filepath.Join(pluginDir, "scripts", "check.sh"), "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(pluginDir, "scripts", "check.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeConfig(t, filepath.Join(root, "home", ".agents", "config.yaml"),
		"apiVersion: agent-marketplace/v4\nharnesses: [claude, devin]\n")
	badSkill := filepath.Join(pluginDir, "skills", "unsupported")
	if err := os.MkdirAll(badSkill, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(badSkill, "SKILL.md"), "---\nname: \"Invalid Name!!\"\n---\n")
	configPath := filepath.Join(repo, ".agents", "config.yaml")
	before, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}

	output, err := run("inspect", "plugin/review-kit")
	if err != nil {
		t.Fatalf("inspect plugin failed: %v\n%s", err, output)
	}
	for _, want := range []string{
		"review-kit", "Review workflows", filepath.ToSlash(filepath.Join(root, "marketplace")),
		"claude-plugin", "REVISION", "base-kit", "check.sh", "unsupported", "TARGET DELIVERY", "LOSSES", "BLOCKERS",
		"hook.devin.event-unmappable", "plugin.format.dependencies-unsupported",
		"claude: blocked (plugin.format.dependencies-unsupported)",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("inspection omitted %q:\n%s", want, output)
		}
	}
	after, err := os.ReadFile(configPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("inspection changed config: read error=%v\nbefore=%s\nafter=%s", err, before, after)
	}
	if _, err := os.Lstat(filepath.Join(repo, ".agents", "lock.yaml")); !os.IsNotExist(err) {
		t.Fatalf("inspection wrote an acquisition lock: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(repo, ".claude")); !os.IsNotExist(err) {
		t.Fatalf("inspection wrote harness output: %v", err)
	}
}

// spec: plugin-delivery/auto-delivers-claude-plugins-natively-at-user-scope-only
func TestInspectShowsClaudeDeliveryByScopeWhenStatusesDiffer(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	_, run := pluginCommandFixture(t, "    - plugin/review-kit\n")
	output, err := run("inspect", "plugin/review-kit")
	if err != nil {
		t.Fatalf("inspect Claude plugin: %v\n%s", err, output)
	}
	if !strings.Contains(output, "claude: user: native, repo: decomposed") {
		t.Fatalf("inspect did not report Claude's differing scope delivery:\n%s", output)
	}
}

// spec: plugin-packages/install-writes-a-plugin-request
func TestInstallPluginWritesRequestAndSyncsIt(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	repo, run := pluginCommandFixture(t, "    include: []\n")

	output, err := run("install", "plugin/review-kit", "--scope", "repo")
	if err != nil {
		t.Fatalf("install plugin failed: %v\n%s", err, output)
	}
	configBytes, err := os.ReadFile(filepath.Join(repo, ".agents", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(configBytes), "plugin/review-kit") {
		t.Fatalf("install did not write a plugin request:\n%s", configBytes)
	}
	if _, err := os.Stat(filepath.Join(repo, ".claude", "skills", "review-kit-review", "SKILL.md")); err != nil {
		t.Fatalf("repository-scope install did not decompose the plugin member: %v", err)
	}
}

// spec: plugin-packages/remove-retires-the-plugin-only-on-its-last-selection
func TestRemovePluginKeepsCollectionSelectedPluginUntilCollectionRemoval(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	root := pluginLockFixture(t)
	repo := filepath.Join(root, "repo")
	catalogOrigin, catalogWorking := createBareRepoWithWorkingClone(t, "plugin-catalog.git")
	writeCatalogRepo(t, catalogWorking, "")
	commitAndPushAll(t, catalogWorking, "seed plugin")
	collectionOrigin, collectionWorking := createBareRepoWithWorkingClone(t, "plugin-collection.git")
	writeSkill(t, collectionWorking, "unused", "Collection registry layout", nil)
	writeCollection(t, collectionWorking, "review-team",
		"name: review-team\nresources:\n  - {kind: plugin, name: local-kit, registry: file://"+filepath.ToSlash(catalogOrigin)+"}\n")
	commitAndPushAll(t, collectionWorking, "seed collection")
	writeConfig(t, filepath.Join(repo, ".agents", "config.yaml"),
		"apiVersion: agent-marketplace/v4\nmaterialization: {mode: file}\nsources:\n  team: {git: file://"+
			filepath.ToSlash(catalogOrigin)+", ref: main, format: claude-marketplace}\n  bundles: {git: file://"+
			filepath.ToSlash(collectionOrigin)+", ref: main}\nresources:\n  team:\n    - plugin/local-kit\n  bundles:\n    - collection/review-team\n")
	withWorkingDir(t, repo)
	if output, err := executeCommand("sync", "--no-backup"); err != nil {
		t.Fatalf("initial plugin sync failed: %v\n%s", err, output)
	}
	memberPath := filepath.Join(repo, ".claude", "skills", "local-kit-local-skill", "SKILL.md")
	if _, err := os.Stat(memberPath); err != nil {
		t.Fatalf("initial repository-scope auto delivery did not decompose the plugin: %v", err)
	}

	if output, err := executeCommand("remove", "local-kit", "--kind", "plugin"); err != nil {
		t.Fatalf("direct plugin removal failed: %v\n%s", err, output)
	}
	if _, err := os.Stat(memberPath); err != nil {
		t.Fatalf("collection selection should keep the decomposed plugin member: %v", err)
	}
	if output, err := executeCommand("remove", "review-team", "--kind", "collection"); err != nil {
		t.Fatalf("collection removal failed: %v\n%s", err, output)
	}
	if _, err := os.Stat(memberPath); !os.IsNotExist(err) {
		configBytes, readErr := os.ReadFile(filepath.Join(repo, ".agents", "config.yaml"))
		t.Fatalf("last plugin selection was removed but its decomposed member remains: %v; config read=%v\n%s", err, readErr, configBytes)
	}
}

// spec: plugin-packages/plugin-with-dependencies-is-refused
func TestPluginWithDependenciesIsInspectableButNotInstalled(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	repo, run := pluginCommandFixture(t, "    - plugin/review-kit\n")
	root := filepath.Dir(repo)
	catalogDir := filepath.Join(root, "marketplace")
	writeFile(t, filepath.Join(catalogDir, "plugins", "review-kit", ".claude-plugin", "plugin.json"),
		`{"name":"review-kit","dependencies":["base-kit"]}`)
	writePluginSourceFixture(t, filepath.Join(catalogDir, "plugins", "good-kit"), ".claude-plugin", "good-kit", "okay")
	writeFile(t, filepath.Join(catalogDir, ".claude-plugin", "marketplace.json"),
		`{"name":"team","plugins":[{"name":"review-kit","source":"./plugins/review-kit"},{"name":"good-kit","source":"./plugins/good-kit"}]}`)
	looseDir := filepath.Join(root, "loose")
	writeSkill(t, looseDir, "tooling", "Tooling", nil)
	writeConfig(t, filepath.Join(repo, ".agents", "config.yaml"),
		"apiVersion: agent-marketplace/v4\nmaterialization: {mode: file}\nsources:\n  team: {directory: "+
			filepath.ToSlash(catalogDir)+", format: claude-marketplace}\n  loose: {directory: "+
			filepath.ToSlash(looseDir)+"}\nresources:\n  team:\n    - plugin/review-kit\n    - plugin/good-kit\n  loose:\n    - skill/tooling\n")
	withWorkingDir(t, repo)

	inspection, err := run("inspect", "plugin/review-kit")
	if err != nil || !strings.Contains(inspection, "base-kit") {
		t.Fatalf("dependency-declaring plugin must remain inspectable: %v\n%s", err, inspection)
	}
	output, err := run("sync", "--no-backup")
	if err == nil || !strings.Contains(output, "plugin.format.dependencies-unsupported") {
		t.Fatalf("sync must refuse dependencies with the dedicated diagnostic: %v\n%s", err, output)
	}
	for _, path := range []string{
		filepath.Join(repo, ".claude", "skills", "review-kit-review", "SKILL.md"),
	} {
		if _, statErr := os.Lstat(path); !os.IsNotExist(statErr) {
			t.Errorf("dependency-refused plugin member was installed at %s: %v", path, statErr)
		}
	}
	for _, path := range []string{
		filepath.Join(repo, ".claude", "skills", "good-kit-okay", "SKILL.md"),
		filepath.Join(repo, ".claude", "skills", "tooling", "SKILL.md"),
	} {
		if _, statErr := os.Stat(path); statErr != nil {
			t.Errorf("independent resource %s was not installed: %v", path, statErr)
		}
	}
}

// spec: plugin-packages/plugin-lifecycle-runs-no-package-process
func TestPluginLifecycleDoesNotRunPackageScripts(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	marker := filepath.Join(t.TempDir(), "ran-package-process")
	root, run := lockedPluginExportFixture(t, "", false, func(pluginDir string) {
		script := filepath.Join(pluginDir, "scripts", "run.sh")
		writeFile(t, script, "#!/bin/sh\nprintf ran > "+marker+"\n")
		if err := os.Chmod(script, 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(pluginDir, "hooks", "hooks.json"),
			`{"PreToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"`+script+`"}]}]}`)
	})

	original := processstart.Command
	var starts []string
	processstart.Command = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		starts = append(starts, name)
		return exec.CommandContext(ctx, name, args...)
	}
	defer func() { processstart.Command = original }()

	// Remove the lockfile so sync exercises real Git acquisition while the
	// process-start recorder is active and verifies only git runs.
	if err := os.Remove(filepath.Join(root, "repo", ".agents", "lock.yaml")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"sync", "--no-backup"}, {"list"}, {"inspect", "plugin/local-kit"}, {"lock", "--check"},
		{"status"},
		{"export", "plugin/local-kit", "--format", "agent-plugin", "--out", filepath.Join(root, "exported"), "--allow-loss"},
	} {
		output, err := run(args...)
		if err != nil {
			t.Fatalf("%v failed: %v\n%s", args, err, output)
		}
	}
	if len(starts) == 0 {
		t.Fatal("process-start recorder observed no Git acquisition")
	}
	for _, name := range starts {
		if filepath.Base(name) != "git" {
			t.Errorf("unexpected subprocess %q; starts=%v", name, starts)
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("plugin script ran during lifecycle operations: %v", err)
	}
}

// spec: plugin-packages/status-separates-locked-and-installed-revisions
func TestStatusSeparatesPluginLockedAndInstalledRevisionsAfterBlockedUpdate(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	root := pluginLockFixture(t)
	repo := filepath.Join(root, "repo")
	origin, working := createBareRepoWithWorkingClone(t, "plugin-status.git")
	writeCatalogRepo(t, working, "")
	commitAndPushAll(t, working, "initial plugin")
	writeConfig(t, filepath.Join(repo, ".agents", "config.yaml"),
		"apiVersion: agent-marketplace/v4\nmaterialization: {mode: file}\nharnesses: [devin]\nsources:\n  team: {git: file://"+
			filepath.ToSlash(origin)+", ref: main, format: claude-marketplace}\nresources:\n  team:\n    - plugin/local-kit\n")
	withWorkingDir(t, repo)
	if output, err := executeCommand("sync", "--no-backup"); err != nil {
		t.Fatalf("initial plugin sync failed: %v\n%s", err, output)
	}
	oldCommitBytes, err := exec.Command("git", "-C", working, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	oldCommit := strings.TrimSpace(string(oldCommitBytes))
	addUnmappableDevinHook(t, filepath.Join(working, "plugins", "local-kit"))
	commitAndPushAll(t, working, "add blocked hook")
	newCommitBytes, err := exec.Command("git", "-C", working, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	newCommit := strings.TrimSpace(string(newCommitBytes))
	if output, err := executeCommand("update"); err == nil {
		t.Fatalf("update with an unmappable plugin member succeeded:\n%s", output)
	}

	output, err := executeCommand("status")
	report := output
	if err != nil {
		report += err.Error()
	}
	if err != nil && !strings.Contains(report, "hook.devin.event-unmappable") {
		t.Fatalf("status failed: %v\n%s", err, output)
	}
	for _, want := range []string{oldCommit, newCommit, "hook.devin.event-unmappable"} {
		if !strings.Contains(report, want) {
			t.Errorf("status omitted %q:\n%s", want, report)
		}
	}
	states, err := ownership.ReadPluginInstanceStates()
	if err != nil {
		t.Fatal(err)
	}
	var statePath string
	for _, state := range states {
		if state.Name == "local-kit" && state.Target == "devin" {
			statePath, err = ownership.PluginStatePath(state.InstanceKey)
			break
		}
	}
	if err != nil || statePath == "" {
		t.Fatalf("find installed plugin state: %v", err)
	}
	stateBytes, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var legacy map[string]any
	if err := json.Unmarshal(stateBytes, &legacy); err != nil {
		t.Fatal(err)
	}
	delete(legacy["instance"].(map[string]any), "source_revision")
	legacyBytes, err := json.MarshalIndent(legacy, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, append(legacyBytes, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err = executeCommand("status")
	if err != nil && !strings.Contains(output+err.Error(), "hook.devin.event-unmappable") {
		t.Fatalf("status with older ownership state failed: %v\n%s", err, output)
	}
	if !strings.Contains(output, "INSTALLED REVISION") || !strings.Contains(output, "unknown") {
		t.Fatalf("status did not provide a clear fallback for ownership state without source_revision:\n%s", output)
	}
}
