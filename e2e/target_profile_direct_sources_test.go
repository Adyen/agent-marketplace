package e2e_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/gitidentity"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
)

// spec: target-profile-place/local-directory-target-package-deploys-with-built-in-profile-after-approval
// spec: target-profile-place/git-registry-target-package-pins-in-acquisition-lock-and-deploys-after-approval
// spec: target-profile-place/unapproved-or-colliding-git-and-local-target-packages-still-fail-closed
func TestTargetProfilePackagesFromDirectSources(t *testing.T) {
	env := newEnv(t)
	env.InitGitRepo()

	localRoot := filepath.Join(env.workspace, "local-place-source")
	nightLightManifest := directPlacePackageManifest("herdr-app", "night-light") + `metadata:
  requires:
    - herdr-app/mod:missing-addon
`
	files := map[string]string{
		"packages/herdr-app/mod/night-light/agent-marketplace.yaml": nightLightManifest,
		"packages/herdr-app/mod/night-light/payload/guide.md":       "local source one\n",
		"packages/herdr-app/mod/moon-light/agent-marketplace.yaml":  directPlacePackageManifest("herdr-app", "moon-light"),
		"packages/herdr-app/mod/moon-light/payload/guide.md":        "git source",
		"profiles/invented-local.yaml":                              directPlaceProfile("invented-local"),
		"packages/invented-local/mod/local-addon/agent-marketplace.yaml": directPlacePackageManifest(
			"invented-local", "local-addon",
		),
		"packages/invented-local/mod/local-addon/payload/guide.md": "local profile\n",
		"profiles/invented-git.yaml":                               directPlaceProfile("invented-git"),
		"packages/invented-git/mod/git-addon/agent-marketplace.yaml": directPlacePackageManifest(
			"invented-git", "git-addon",
		),
		"packages/invented-git/mod/git-addon/payload/guide.md": "git profile\n",
	}
	writeDirectPlaceSourceTree(t, localRoot, files, "local source one\n")
	gitFiles := make(map[string]string, len(files))
	for name, content := range files {
		gitFiles[filepath.ToSlash(filepath.Join("nested-registry", filepath.FromSlash(name)))] = content
	}
	for name, content := range SkillsOnly(Skill{Name: "locked-resource", Description: "Shared origin lock root"}) {
		gitFiles[filepath.ToSlash(filepath.Join("harness-registry", filepath.FromSlash(name)))] = content
	}
	gitURL := env.CreateBareRepo("direct-place", gitFiles)
	gitOrigin, err := gitidentity.CanonicalV1(gitURL)
	if err != nil {
		t.Fatal(err)
	}
	localURL, err := filepath.Abs(localRoot)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(env.home, ".agents", "config.yaml")
	writeConfig := func(targets string) {
		t.Helper()
		env.WriteFile("/root/.agents/config.yaml", fmt.Sprintf(`apiVersion: agent-marketplace/v4
targets: %s
sources:
  local: {directory: %q}
  remote: {git: %q, ref: main, path: nested-registry}
  harness: {git: %q, ref: main, path: harness-registry}
resources:
  local:
    include:
      - invented-local.mod/local-addon
      - target-profile/invented-local
      - herdr-app.mod/night-light
  remote:
    include:
      - invented-git.mod/git-addon
      - target-profile/invented-git
      - herdr-app.mod/moon-light
  harness:
    include:
      - skill/locked-resource
    harnesses: [factory]
`, targets, localURL, gitURL, gitURL))
	}
	writeConfig("[herdr-app, invented-local, invented-git]")
	herdrRoot := filepath.Join(env.home, ".config", "herdr-app")
	for _, root := range []string{
		herdrRoot,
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

	initial := env.RunAMWithEnv(commandEnv, "sync")
	if initial.ExitCode != 0 {
		t.Fatalf("sync with unapproved targets failed (exit %d):\n%s", initial.ExitCode, initial.Combined)
	}
	for _, installed := range []string{
		filepath.Join(env.home, ".config", "herdr-app", "mods", "night-light", "guide.md"),
		filepath.Join(env.home, ".config", "herdr-app", "mods", "moon-light", "guide.md"),
		filepath.Join(env.home, ".config", "invented-local", "mods", "local-addon", "guide.md"),
		filepath.Join(env.home, ".config", "invented-git", "mods", "git-addon", "guide.md"),
	} {
		if _, err := os.Stat(installed); !os.IsNotExist(err) {
			t.Fatalf("unapproved target wrote %s: %v", installed, err)
		}
	}

	lockPaths, err := config.ResolveConfigLockPaths(configPath)
	if err != nil {
		t.Fatal(err)
	}
	lockBytes, err := os.ReadFile(lockPaths.CanonicalLock)
	if err != nil {
		t.Fatalf("read v2 Git acquisition lock: %v", err)
	}
	locked, err := lockfile.Decode(lockBytes)
	if err != nil || locked.APIVersion != lockfile.APIVersionV2 || locked.Scope != lockfile.ScopeUser {
		t.Fatalf("decode user acquisition lock = %#v, %v", locked, err)
	}
	commitOutput, err := exec.Command("git", "-C", filepath.Join(env.repos, "direct-place.git"), "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("resolve Git fixture commit: %v", err)
	}
	wantCommit := "sha1:" + strings.TrimSpace(string(commitOutput))
	pinned := false
	for _, registry := range locked.Registries {
		if registry.URL == gitOrigin && registry.Ref == "main" && registry.Commit.String() == wantCommit {
			pinned = true
		}
	}
	if !pinned {
		t.Fatalf("v2 lock does not pin %s@main to %s: %#v", gitOrigin, wantCommit, locked.Registries)
	}

	approvals := make(map[string]string, 3)
	for _, targetID := range []string{"herdr-app", "invented-local", "invented-git"} {
		stdout := runTargetPlaceConfirmation(t, env, commandEnv, "target", "approve", targetID, "--json")
		var result struct {
			Status  string `json:"status"`
			Binding struct {
				InstallationID string `json:"installation_id"`
			} `json:"binding"`
		}
		if err := json.Unmarshal(stdout, &result); err != nil {
			t.Fatalf("decode %s approval: %v\n%s", targetID, err, stdout)
		}
		if result.Status != "approved" || len(result.Binding.InstallationID) != 64 {
			t.Fatalf("approval for %s = %s", targetID, stdout)
		}
		approvals[targetID] = result.Binding.InstallationID
	}
	writeConfig("[]")
	for _, targetID := range []string{"herdr-app", "invented-local", "invented-git"} {
		enable := env.RunAM("target", "enable", targetID)
		env.AssertExitCode(enable, 0)
	}
	disable := env.RunAM("target", "disable", "invented-git")
	env.AssertExitCode(disable, 0)
	reEnable := env.RunAM("target", "enable", "invented-git")
	env.AssertExitCode(reEnable, 0)
	configured, err := os.ReadFile(configPath)
	if err != nil || !bytes.Contains(configured, []byte("herdr-app.mod/night-light")) ||
		!bytes.Contains(configured, []byte("invented-local.mod/local-addon")) ||
		!bytes.Contains(configured, []byte("invented-git.mod/git-addon")) {
		t.Fatalf("target enable changed or lost direct selections: %v\n%s", err, configured)
	}

	for _, name := range []string{"night-light", "moon-light"} {
		collision := filepath.Join(herdrRoot, "mods", name, "guide.md")
		if err := os.MkdirAll(filepath.Dir(collision), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(collision, []byte("unowned bytes\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	collided := env.RunAMWithEnv(commandEnv, "sync")
	if !strings.Contains(collided.Combined, "unowned path is occupied") {
		t.Fatalf("sync did not refuse unowned local/Git collisions:\n%s", collided.Combined)
	}
	for _, name := range []string{"night-light", "moon-light"} {
		collision := filepath.Join(herdrRoot, "mods", name, "guide.md")
		if got, err := os.ReadFile(collision); err != nil || string(got) != "unowned bytes\n" {
			t.Fatalf("collision changed unowned %s bytes: %q, %v", name, got, err)
		}
	}
	for _, name := range []string{"night-light", "moon-light"} {
		if err := os.Remove(filepath.Join(herdrRoot, "mods", name, "guide.md")); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(herdrRoot, "mods", "moon-light")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(herdrRoot, "mods", "night-light")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(herdrRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(herdrRoot, "keep.txt")
	if err := os.WriteFile(keep, []byte("unowned root file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	synced := env.RunAMWithEnv(commandEnv, "sync")
	if synced.ExitCode != 0 {
		t.Fatalf("sync after approval failed (exit %d):\n%s", synced.ExitCode, synced.Combined)
	}
	if !strings.Contains(synced.Combined, "target.place.unmet-prerequisite:") ||
		!strings.Contains(synced.Combined, "missing-addon") {
		t.Fatalf("sync omitted direct package prerequisite warning:\n%s", synced.Combined)
	}

	nightLightPath := filepath.Join(herdrRoot, "mods", "night-light", "guide.md")
	installedBefore, err := os.ReadFile(nightLightPath)
	if err != nil {
		t.Fatalf("read installed night-light package before containment check: %v", err)
	}
	sidecarPath := filepath.Join(localRoot, "packages", "herdr-app", "mod", "night-light", "agent-marketplace.yaml")
	sidecar, err := os.ReadFile(sidecarPath)
	if err != nil {
		t.Fatal(err)
	}
	disallowedSidecar := bytes.Replace(
		sidecar,
		[]byte("destination_path: mods/night-light/guide.md"),
		[]byte("destination_path: outside/blocked.txt"),
		1,
	)
	if bytes.Equal(disallowedSidecar, sidecar) {
		t.Fatal("night-light sidecar did not contain the expected destination")
	}
	if err := os.WriteFile(sidecarPath, disallowedSidecar, 0o644); err != nil {
		t.Fatal(err)
	}
	refused := env.RunAMWithEnv(commandEnv, "sync")
	if refused.ExitCode == 0 || !strings.Contains(refused.Combined, "marketplace.package.destination-invalid") {
		t.Fatalf("sync did not refuse the profile-disallowed destination:\n%s", refused.Combined)
	}
	rejectedPath := filepath.Join(herdrRoot, "outside", "blocked.txt")
	if _, err := os.Lstat(rejectedPath); !os.IsNotExist(err) {
		t.Fatalf("sync wrote the profile-disallowed destination %s: %v", rejectedPath, err)
	}
	installedAfter, err := os.ReadFile(nightLightPath)
	if err != nil || !bytes.Equal(installedAfter, installedBefore) {
		t.Fatalf("containment refusal changed installed night-light bytes: %q, %v", installedAfter, err)
	}
	if err := os.WriteFile(sidecarPath, sidecar, 0o644); err != nil {
		t.Fatalf("restore night-light sidecar: %v", err)
	}
	removeWholeDirectGitSnapshot(t, env.home, "nested-registry", "harness-registry")
	check := env.RunAMWithEnv(commandEnv, "sync", "--check")
	if check.ExitCode != 0 {
		t.Fatalf("sync --check after direct-source deployment failed (exit %d):\n%s", check.ExitCode, check.Combined)
	}
	status := env.RunAMWithEnv(commandEnv, "status")
	if status.ExitCode != 0 || !strings.Contains(status.Combined, "git-addon") ||
		!strings.Contains(status.Combined, "missing-addon") {
		t.Fatalf("status omitted direct Git place package (exit %d):\n%s", status.ExitCode, status.Combined)
	}
	localPayload := filepath.Join(localRoot, "packages", "herdr-app", "mod", "night-light", "payload", "guide.md")
	if err := os.WriteFile(localPayload, []byte("local source two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	refreshed := env.RunAMWithEnv(commandEnv, "sync")
	if refreshed.ExitCode != 0 {
		t.Fatalf("sync live local source update failed (exit %d):\n%s", refreshed.ExitCode, refreshed.Combined)
	}
	localProfilePath := filepath.Join(localRoot, "profiles", "invented-local.yaml")
	localProfile, err := os.ReadFile(localProfilePath)
	if err != nil {
		t.Fatal(err)
	}
	updatedProfile := bytes.Replace(localProfile, []byte("label: invented-local"), []byte("label: invented-local updated"), 1)
	if bytes.Equal(updatedProfile, localProfile) {
		t.Fatal("local profile fixture did not contain its expected label")
	}
	if err := os.WriteFile(localProfilePath, updatedProfile, 0o644); err != nil {
		t.Fatal(err)
	}
	profileChanged := env.RunAMWithEnv(commandEnv, "sync")
	if profileChanged.ExitCode != 0 {
		t.Fatalf("sync after a local profile identity change failed (exit %d):\n%s", profileChanged.ExitCode, profileChanged.Combined)
	}
	localInstalled := filepath.Join(env.home, ".config", "invented-local", "mods", "local-addon", "guide.md")
	if got, err := os.ReadFile(localInstalled); err != nil || string(got) != "local profile\n" {
		t.Fatalf("unapproved local profile change altered its installed package: %q, %v", got, err)
	}
	reApproval := runTargetPlaceConfirmation(t, env, commandEnv, "target", "approve", "invented-local", "--json")
	var updatedApproval struct {
		Status  string `json:"status"`
		Binding struct {
			InstallationID string `json:"installation_id"`
		} `json:"binding"`
	}
	if err := json.Unmarshal(reApproval, &updatedApproval); err != nil ||
		updatedApproval.Status != "approved" || len(updatedApproval.Binding.InstallationID) != 64 {
		t.Fatalf("local profile reapproval = %s, err=%v", reApproval, err)
	}
	approvals["invented-local"] = updatedApproval.Binding.InstallationID
	reapprovedSync := env.RunAMWithEnv(commandEnv, "sync")
	if reapprovedSync.ExitCode != 0 {
		t.Fatalf("sync after local profile reapproval failed (exit %d):\n%s", reapprovedSync.ExitCode, reapprovedSync.Combined)
	}
	for _, check := range []struct {
		targetID, locator string
	}{
		{"herdr-app", "herdr-app.mod/night-light"},
		{"herdr-app", "herdr-app.mod/moon-light"},
		{"invented-local", "invented-local.mod/local-addon"},
		{"invented-git", "invented-git.mod/git-addon"},
	} {
		verified := env.RunAMWithEnv(commandEnv, "target", "verify", check.locator, "--installation", approvals[check.targetID])
		if verified.ExitCode != 0 || !strings.Contains(verified.Combined, "Verified "+check.locator) {
			t.Fatalf("target verify %s failed (exit %d):\n%s", check.locator, verified.ExitCode, verified.Combined)
		}
	}
	if got, err := os.ReadFile(filepath.Join(herdrRoot, "mods", "night-light", "guide.md")); err != nil || string(got) != "local source two\n" {
		t.Fatalf("live local package bytes = %q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(herdrRoot, "mods", "moon-light", "guide.md")); err != nil || string(got) != "git source\n" {
		t.Fatalf("pinned Git package bytes = %q, %v", got, err)
	}

	for _, targetID := range []string{"herdr-app", "invented-local", "invented-git"} {
		retired := runTargetPlaceConfirmation(t, env, commandEnv, "target", "retire", approvals[targetID])
		if !bytes.Contains(retired, []byte("Retired "+approvals[targetID])) {
			t.Fatalf("retirement of %s did not confirm its installation:\n%s", targetID, retired)
		}
	}
	for _, installed := range []string{
		filepath.Join(herdrRoot, "mods", "night-light", "guide.md"),
		filepath.Join(herdrRoot, "mods", "moon-light", "guide.md"),
		filepath.Join(env.home, ".config", "invented-local", "mods", "local-addon", "guide.md"),
		filepath.Join(env.home, ".config", "invented-git", "mods", "git-addon", "guide.md"),
	} {
		if _, err := os.Stat(installed); !os.IsNotExist(err) {
			t.Fatalf("retirement retained owned package file %s: %v", installed, err)
		}
	}
	if got, err := os.ReadFile(keep); err != nil || string(got) != "unowned root file\n" {
		t.Fatalf("retirement changed unowned target-root file: %q, %v", got, err)
	}
}

func directPlacePackageManifest(targetID, name string) string {
	return fmt.Sprintf(`target_id: %s
kind: %s/mod
name: %s
files:
  - source_path: guide.md
    destination_path: mods/%s/guide.md
`, targetID, targetID, name, name)
}

func directPlaceProfile(targetID string) string {
	return fmt.Sprintf(`apiVersion: agent-marketplace.io/target-profile/v1
id: %s
label: %s
platforms: [macos, linux]
roots:
  user:
    default:
      macos: {base: home, path: .config/%s}
      linux: {base: xdg-config, path: %s}
    allowed_bases: [home, xdg-config]
host: {executable: direct-place-check}
checks:
  initial-load: {scope: eager-package-load, argv: [check, "{subject}"], subject: {under: mods, component: package-name}}
kinds:
  mod: {deliver: place, into: [mods/], verify: initial-load}
`, targetID, targetID, targetID, targetID)
}

func writeDirectPlaceSourceTree(t *testing.T, root string, files map[string]string, localPayload string) {
	t.Helper()
	for name, content := range files {
		if name == "packages/herdr-app/mod/night-light/payload/guide.md" {
			content = localPayload
		}
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func removeWholeDirectGitSnapshot(t *testing.T, home, nestedRoot, harnessRoot string) {
	t.Helper()
	snapshots := filepath.Join(home, ".cache", "agent-marketplace", "exact-git", "snapshots")
	entries, err := os.ReadDir(snapshots)
	if err != nil {
		t.Fatalf("read exact Git snapshots: %v", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		snapshot := filepath.Join(snapshots, entry.Name())
		_, nestedErr := os.Stat(filepath.Join(snapshot, nestedRoot))
		if os.IsNotExist(nestedErr) {
			continue
		}
		if nestedErr != nil {
			t.Fatalf("inspect exact Git snapshot %s: %v", snapshot, nestedErr)
		}
		_, harnessErr := os.Stat(filepath.Join(snapshot, harnessRoot))
		if os.IsNotExist(harnessErr) {
			continue
		}
		if harnessErr != nil {
			t.Fatalf("inspect exact Git snapshot %s: %v", snapshot, harnessErr)
		}
		if err := os.RemoveAll(snapshot); err != nil {
			t.Fatalf("remove whole exact Git snapshot %s: %v", snapshot, err)
		}
	}
}
