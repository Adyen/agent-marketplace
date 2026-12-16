package e2e_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// spec: target-profile-place/fresh-sync-and-partial-collision-isolation
func TestAdapterSyncFreshBootstrapAndCollisionIsolation(t *testing.T) {
	env, commandEnv, herdrRoot, stateRoot := newAdapterResilienceFixture(t)

	t.Run("fresh machine sync places skills and reports pending-trust", func(t *testing.T) {
		fresh := env.RunAMWithEnv(commandEnv, "sync")
		if fresh.ExitCode != 0 {
			t.Fatalf("fresh-machine sync failed (exit %d):\n%s", fresh.ExitCode, fresh.Combined)
		}
		if strings.Contains(fresh.Combined, "state-root-invalid") {
			t.Errorf("fresh-machine sync refused on an absent state root:\n%s", fresh.Combined)
		}
		for _, want := range []string{"pending-trust", "herdr-app", "invented-local", "invented-git"} {
			if !strings.Contains(fresh.Combined, want) {
				t.Errorf("fresh sync did not report %q:\n%s", want, fresh.Combined)
			}
		}
		skill := filepath.Join(env.home, ".factory", "skills", "fresh-skill", "SKILL.md")
		if _, err := os.Stat(skill); err != nil {
			t.Errorf("configured skill was not materialized: %v", err)
		}
		if _, err := os.Stat(filepath.Join(herdrRoot, "mods")); !os.IsNotExist(err) {
			t.Errorf("untrusted adapter placed files, stat error = %v, want absent", err)
		}
	})

	t.Run("unsafe existing state root refuses closed", func(t *testing.T) {
		if err := os.MkdirAll(stateRoot, 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(stateRoot, 0o777); err != nil {
			t.Fatal(err)
		}
		unsafe := env.RunAMWithEnv(commandEnv, "sync")
		if unsafe.ExitCode == 0 {
			t.Errorf("sync accepted a group/world-writable state root:\n%s", unsafe.Combined)
		}
		if !strings.Contains(unsafe.Combined, "target.approval.state-root-invalid") {
			t.Errorf("unsafe state-root refusal missing diagnostic:\n%s", unsafe.Combined)
		}
		if err := os.Chmod(stateRoot, 0o700); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("trusted adapter sync isolates unowned collisions", func(t *testing.T) {
		stdout := runTargetPlaceConfirmation(t, env, commandEnv, "adapter", "trust", "herdr-app", "--json")
		var approval struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(stdout, &approval); err != nil || approval.Status != "trusted" {
			t.Fatalf("adapter trust herdr-app: %v\n%s", err, stdout)
		}
		colliding := filepath.Join(herdrRoot, "mods", "night-light", "guide.md")
		if err := os.MkdirAll(filepath.Dir(colliding), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(colliding, []byte("unowned bytes\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		sync := env.RunAMWithEnv(commandEnv, "sync")
		sibling := filepath.Join(herdrRoot, "mods", "moon-light", "guide.md")
		got, err := os.ReadFile(sibling)
		if err != nil || strings.TrimSpace(string(got)) != "clean sibling" {
			t.Fatalf("clean sibling resource was not placed alongside the collision: %q, %v\nsync output:\n%s",
				got, err, sync.Combined)
		}
		if data, err := os.ReadFile(colliding); err != nil || string(data) != "unowned bytes\n" {
			t.Errorf("unowned colliding path was modified: %q, %v", data, err)
		}
		if !strings.Contains(sync.Combined, "unowned path is occupied") && !strings.Contains(sync.Combined, "night-light") {
			t.Errorf("sync did not report the refused collision:\n%s", sync.Combined)
		}
		if strings.Contains(sync.Combined, "Place delivery") {
			t.Errorf("sync still prints Place delivery terminology:\n%s", sync.Combined)
		}
	})
}

// spec: target-profile-place/complete-cli-adapter-visibility-and-drift-reporting
func TestAdapterCLIVIsibilityAndDriftStatus(t *testing.T) {
	env, commandEnv, herdrRoot, _ := newAdapterResilienceFixture(t)

	// First sync creates the user acquisition lock that list and status read.
	if first := env.RunAMWithEnv(commandEnv, "sync"); first.ExitCode != 0 {
		t.Fatalf("bootstrap sync failed (exit %d):\n%s", first.ExitCode, first.Combined)
	}

	t.Run("adapter list includes local and git adapters", func(t *testing.T) {
		for _, args := range [][]string{{"adapter", "list"}, {"adapter", "list", "--json"}} {
			list := env.RunAMWithEnv(commandEnv, args...)
			if list.ExitCode != 0 {
				t.Fatalf("%s failed (exit %d):\n%s", strings.Join(args, " "), list.ExitCode, list.Combined)
			}
			for _, want := range []string{"herdr-app", "invented-local", "invented-git", "pending-trust"} {
				if !strings.Contains(list.Combined, want) {
					t.Errorf("%s output missing %q:\n%s", strings.Join(args, " "), want, list.Combined)
				}
			}
		}
	})

	t.Run("list surfaces configured and available adapter resources", func(t *testing.T) {
		list := env.RunAMWithEnv(commandEnv, "list")
		if list.ExitCode != 0 {
			t.Fatalf("list failed (exit %d):\n%s", list.ExitCode, list.Combined)
		}
		for _, want := range []string{"fresh-skill", "night-light", "moon-light", "local-addon", "git-addon"} {
			if !strings.Contains(list.Combined, want) {
				t.Errorf("list output missing %q:\n%s", want, list.Combined)
			}
		}
		if !strings.Contains(list.Combined, "git-extra") {
			t.Errorf("list output missing unselected available resource %q:\n%s", "git-extra", list.Combined)
		}
	})

	if err := os.MkdirAll(herdrRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	stdout := runTargetPlaceConfirmation(t, env, commandEnv, "adapter", "trust", "herdr-app", "--json")
	var approval struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(stdout, &approval); err != nil || approval.Status != "trusted" {
		t.Fatalf("adapter trust herdr-app: %v\n%s", err, stdout)
	}
	sync := env.RunAMWithEnv(commandEnv, "sync")
	drifted := filepath.Join(herdrRoot, "mods", "moon-light", "guide.md")
	if got, err := os.ReadFile(drifted); err != nil || strings.TrimSpace(string(got)) != "clean sibling" {
		t.Fatalf("sync did not place moon-light: %q, %v\n%s", got, err, sync.Combined)
	}
	if err := os.WriteFile(drifted, []byte("edited by the user\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("status reports adapter drift concisely", func(t *testing.T) {
		status := env.RunAMWithEnv(commandEnv, "status")
		if status.ExitCode != 0 {
			t.Fatalf("status failed (exit %d):\n%s", status.ExitCode, status.Combined)
		}
		if !strings.Contains(status.Combined, "ADAPTER RESOURCES") {
			t.Errorf("status output lacks ADAPTER RESOURCES terminology:\n%s", status.Combined)
		}
		if strings.Contains(status.Combined, "PLACE PACKAGES") {
			t.Errorf("status still prints PLACE PACKAGES terminology:\n%s", status.Combined)
		}
		if !strings.Contains(status.Combined, filepath.ToSlash(filepath.Join("mods", "moon-light", "guide.md"))) {
			t.Errorf("status does not name the drifted adapter file:\n%s", status.Combined)
		}
		if strings.Contains(status.Combined, "In sync") {
			t.Errorf("status DRIFT summary claims In sync despite a drifted adapter file:\n%s", status.Combined)
		}
		if strings.Contains(status.Combined, "canonical root:") {
			t.Errorf("default status dumps per-resource evidence lines:\n%s", status.Combined)
		}
	})

	t.Run("status verbose and json expose full evidence", func(t *testing.T) {
		verbose := env.RunAMWithEnv(commandEnv, "status", "--verbose")
		if verbose.ExitCode != 0 {
			t.Fatalf("status --verbose failed (exit %d):\n%s", verbose.ExitCode, verbose.Combined)
		}
		for _, want := range []string{"canonical root:", "installation:"} {
			if !strings.Contains(verbose.Combined, want) {
				t.Errorf("status --verbose omitted evidence key %q:\n%s", want, verbose.Combined)
			}
		}
		jsonOut := env.RunAMWithEnv(commandEnv, "status", "--json")
		if jsonOut.ExitCode != 0 {
			t.Fatalf("status --json failed (exit %d):\n%s", jsonOut.ExitCode, jsonOut.Combined)
		}
		var decoded any
		if err := json.Unmarshal([]byte(jsonOut.Stdout), &decoded); err != nil {
			t.Fatalf("status --json is not valid JSON: %v\n%s", err, jsonOut.Stdout)
		}
		if !strings.Contains(jsonOut.Stdout, "herdr-app") || !strings.Contains(jsonOut.Stdout, "moon-light") {
			t.Errorf("status --json omits adapter resource evidence:\n%s", jsonOut.Stdout)
		}
	})
}

// newAdapterResilienceFixture configures one local-directory and one Git
// registry with three adapters, four adapter resources, and two skills, all
// selected but untrusted.
func newAdapterResilienceFixture(t *testing.T) (*Env, map[string]string, string, string) {
	t.Helper()
	env := newEnv(t)
	env.InitGitRepo()

	localRoot := filepath.Join(env.workspace, "adapter-local-source")
	writeDirectPlaceSourceTree(t, localRoot, map[string]string{
		"adapters/invented-local.yaml": directPlaceProfile("invented-local"),
		"resources/invented-local/mod/local-addon/agent-marketplace.yaml": directPlacePackageManifest(
			"invented-local", "local-addon"),
		"resources/invented-local/mod/local-addon/payload/guide.md": "local addon\n",
		"skills/local-skill/SKILL.md":                               "---\nname: local-skill\ndescription: local registry layout marker\n---\n",
	}, "")

	gitURL := env.CreateBareRepo("adapter-resilience", map[string]string{
		"nested-registry/adapters/invented-git.yaml": directPlaceProfile("invented-git"),
		"nested-registry/resources/invented-git/mod/git-addon/agent-marketplace.yaml": directPlacePackageManifest(
			"invented-git", "git-addon"),
		"nested-registry/resources/invented-git/mod/git-addon/payload/guide.md": "git addon\n",
		"nested-registry/resources/invented-git/mod/git-extra/agent-marketplace.yaml": directPlacePackageManifest(
			"invented-git", "git-extra"),
		"nested-registry/resources/invented-git/mod/git-extra/payload/guide.md": "unselected extra\n",
		"nested-registry/resources/herdr-app/mod/night-light/agent-marketplace.yaml": directPlacePackageManifest(
			"herdr-app", "night-light"),
		"nested-registry/resources/herdr-app/mod/night-light/payload/guide.md": "colliding package\n",
		"nested-registry/resources/herdr-app/mod/moon-light/agent-marketplace.yaml": directPlacePackageManifest(
			"herdr-app", "moon-light"),
		"nested-registry/resources/herdr-app/mod/moon-light/payload/guide.md": "clean sibling\n",
		"nested-registry/skills/fresh-skill/SKILL.md":                         "---\nname: fresh-skill\ndescription: adapter resilience fixture\n---\n",
	})
	localURL, err := filepath.Abs(localRoot)
	if err != nil {
		t.Fatal(err)
	}
	env.WriteFile("/root/.agents/config.yaml", fmt.Sprintf(`apiVersion: agent-marketplace/v4
targets: [factory, herdr-app, invented-local, invented-git]
sources:
  local: {directory: %q}
  remote: {git: %q, ref: main, path: nested-registry}
resources:
  local:
    include:
      - adapter/invented-local
      - invented-local.mod/local-addon
      - skill/local-skill
    harnesses: [factory]
  remote:
    include:
      - adapter/invented-git
      - invented-git.mod/git-addon
      - herdr-app.mod/night-light
      - herdr-app.mod/moon-light
      - skill/fresh-skill
    harnesses: [factory]
`, localURL, gitURL))

	// Target roots exist (hosts installed); only trust is pending.
	for _, root := range []string{
		filepath.Join(env.home, ".config", "herdr-app"),
		filepath.Join(env.home, ".config", "invented-local"),
		filepath.Join(env.home, ".config", "invented-git"),
	} {
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	binDir := t.TempDir()
	for _, executable := range []string{"herdr-app", "direct-place-check"} {
		if err := os.WriteFile(filepath.Join(binDir, executable), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	commandEnv := map[string]string{
		"PATH": strings.Join([]string{binDir, env.path}, string(os.PathListSeparator)),
	}
	return env, commandEnv,
		filepath.Join(env.home, ".config", "herdr-app"),
		filepath.Join(env.home, ".local", "state", "agent-marketplace")
}
