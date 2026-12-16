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
	"github.com/Adyen/agent-marketplace/internal/rootkey"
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
		"resources/herdr-app/mod/night-light/agent-marketplace.yaml": nightLightManifest,
		"resources/herdr-app/mod/night-light/payload/guide.md":       "local source one\n",
		"resources/herdr-app/mod/moon-light/agent-marketplace.yaml":  directPlacePackageManifest("herdr-app", "moon-light"),
		"resources/herdr-app/mod/moon-light/payload/guide.md":        "git source",
		"adapters/invented-local.yaml":                              directPlaceProfile("invented-local"),
		"resources/invented-local/mod/local-addon/agent-marketplace.yaml": directPlacePackageManifest(
			"invented-local", "local-addon",
		),
		"resources/invented-local/mod/local-addon/payload/guide.md": "local profile\n",
		"adapters/invented-git.yaml":                               directPlaceProfile("invented-git"),
		"resources/invented-git/mod/git-addon/agent-marketplace.yaml": directPlacePackageManifest(
			"invented-git", "git-addon",
		),
		"resources/invented-git/mod/git-addon/payload/guide.md": "git profile\n",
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
      - adapter/invented-local
      - herdr-app.mod/night-light
  remote:
    include:
      - invented-git.mod/git-addon
      - adapter/invented-git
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
	pushRegistryFiles(t, gitURL, map[string]string{
		"nested-registry/resources/herdr-app/mod/moon-light/payload/guide.md": "moving Git head\n",
	})

	approvals := make(map[string]string, 3)
	for _, targetID := range []string{"herdr-app", "invented-local", "invented-git"} {
		trustArgs := []string{"adapter", "trust", targetID, "--json"}
		if targetID == "herdr-app" {
			trustArgs = append(trustArgs, "--enable")
		}
		stdout := runTargetPlaceConfirmation(t, env, commandEnv, trustArgs...)
		var result struct {
			Status  string `json:"status"`
			Binding struct {
				InstallationID string `json:"installation_id"`
			} `json:"binding"`
		}
		if err := json.Unmarshal(stdout, &result); err != nil {
			t.Fatalf("decode %s approval: %v\n%s", targetID, err, stdout)
		}
		if result.Status != "trusted" || len(result.Binding.InstallationID) != 64 {
			t.Fatalf("approval for %s = %s", targetID, stdout)
		}
		approvals[targetID] = result.Binding.InstallationID
	}
	writeConfig("[]")
	for _, targetID := range []string{"herdr-app", "invented-local", "invented-git"} {
		enable := env.RunAM("adapter", "enable", targetID)
		env.AssertExitCode(enable, 0)
	}
	disable := env.RunAM("adapter", "disable", "invented-git")
	env.AssertExitCode(disable, 0)
	reEnable := env.RunAM("adapter", "enable", "invented-git")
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
	for _, name := range []string{"night-light", "moon-light"} {
		collision := filepath.Join(herdrRoot, "mods", name, "guide.md")
		relative := filepath.ToSlash(filepath.Join("mods", name, "guide.md"))
		diagnostic := relative + ": unowned path is occupied"
		if collided.ExitCode != 0 || strings.Count(collided.Combined, diagnostic) != 1 {
			t.Fatalf("sync collision for %s = exit %d:\n%s", relative, collided.ExitCode, collided.Combined)
		}
		if got, err := os.ReadFile(collision); err != nil || string(got) != "unowned bytes\n" {
			t.Fatalf("collision changed unowned %s bytes: %q, %v", name, got, err)
		}
		if err := os.Remove(collision); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Dir(collision)); err != nil {
			t.Fatal(err)
		}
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
	deployedLockBytes, err := os.ReadFile(lockPaths.CanonicalLock)
	if err != nil || !bytes.Equal(deployedLockBytes, lockBytes) {
		t.Fatalf("clean deploy changed the pinned Git lock: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(herdrRoot, "mods", "moon-light", "guide.md")); err != nil || string(got) != "git source\n" {
		t.Fatalf("deployed pinned Git package bytes = %q, %v", got, err)
	}

	nightLightPath := filepath.Join(herdrRoot, "mods", "night-light", "guide.md")
	installedBefore, err := os.ReadFile(nightLightPath)
	if err != nil {
		t.Fatalf("read installed night-light package before containment check: %v", err)
	}
	sidecarPath := filepath.Join(localRoot, "resources", "herdr-app", "mod", "night-light", "agent-marketplace.yaml")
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
	check := env.RunAMWithEnv(commandEnv, "sync", "--check")
	if check.ExitCode != 0 {
		t.Fatalf("sync --check after direct-source deployment failed (exit %d):\n%s", check.ExitCode, check.Combined)
	}
	status := env.RunAMWithEnv(commandEnv, "status", "--verbose")
	if status.ExitCode != 0 || !strings.Contains(status.Combined, "git-addon") ||
		!strings.Contains(status.Combined, "missing-addon") {
		t.Fatalf("status omitted direct Git place package (exit %d):\n%s", status.ExitCode, status.Combined)
	}
	localPayload := filepath.Join(localRoot, "resources", "herdr-app", "mod", "night-light", "payload", "guide.md")
	if err := os.WriteFile(localPayload, []byte("local source two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	refreshed := env.RunAMWithEnv(commandEnv, "sync")
	if refreshed.ExitCode != 0 {
		t.Fatalf("sync live local source update failed (exit %d):\n%s", refreshed.ExitCode, refreshed.Combined)
	}
	localProfilePath := filepath.Join(localRoot, "adapters", "invented-local.yaml")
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
	localPackagePayload := filepath.Join(localRoot, "resources", "invented-local", "mod", "local-addon", "payload", "guide.md")
	if err := os.WriteFile(localPackagePayload, []byte("local profile updated\n"), 0o644); err != nil {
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
	reApproval := runTargetPlaceConfirmation(t, env, commandEnv, "adapter", "trust", "invented-local", "--json")
	var updatedApproval struct {
		Status  string `json:"status"`
		Binding struct {
			InstallationID string `json:"installation_id"`
		} `json:"binding"`
	}
	if err := json.Unmarshal(reApproval, &updatedApproval); err != nil ||
		updatedApproval.Status != "trusted" || len(updatedApproval.Binding.InstallationID) != 64 {
		t.Fatalf("local profile reapproval = %s, err=%v", reApproval, err)
	}
	approvals["invented-local"] = updatedApproval.Binding.InstallationID
	reapprovedSync := env.RunAMWithEnv(commandEnv, "sync")
	if reapprovedSync.ExitCode != 0 {
		t.Fatalf("sync after local profile reapproval failed (exit %d):\n%s", reapprovedSync.ExitCode, reapprovedSync.Combined)
	}
	if got, err := os.ReadFile(localInstalled); err != nil || string(got) != "local profile updated\n" {
		t.Fatalf("reapproved local package bytes = %q, %v", got, err)
	}
	for _, check := range []struct {
		targetID, locator string
	}{
		{"herdr-app", "herdr-app.mod/night-light"},
		{"herdr-app", "herdr-app.mod/moon-light"},
		{"invented-local", "invented-local.mod/local-addon"},
		{"invented-git", "invented-git.mod/git-addon"},
	} {
		verified := env.RunAMWithEnv(commandEnv, "resource", "verify", check.locator, "--installation", approvals[check.targetID])
		if verified.ExitCode != 0 || !strings.Contains(verified.Combined, "Verified "+check.locator) {
			t.Fatalf("target verify %s failed (exit %d):\n%s", check.locator, verified.ExitCode, verified.Combined)
		}
	}
	if got, err := os.ReadFile(filepath.Join(herdrRoot, "mods", "night-light", "guide.md")); err != nil || string(got) != "local source two\n" {
		t.Fatalf("live local package bytes = %q, %v", got, err)
	}

	for _, targetID := range []string{"herdr-app", "invented-local", "invented-git"} {
		retired := runTargetPlaceConfirmation(t, env, commandEnv, "adapter", "retire", approvals[targetID])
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
	return fmt.Sprintf(`adapter_id: %s
kind: %s/mod
name: %s
files:
  - source_path: guide.md
    destination_path: mods/%s/guide.md
`, targetID, targetID, name, name)
}

func directPlaceProfile(targetID string) string {
	return fmt.Sprintf(`apiVersion: agent-marketplace.io/adapter/v1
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
		if name == "resources/herdr-app/mod/night-light/payload/guide.md" {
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

// spec: target-profile-place/user-exclusions-suppress-optional-matching-direct-packages
func TestDirectPlaceSourceExclusions(t *testing.T) {
	env := newEnv(t)
	env.InitGitRepo()

	placeRoot := filepath.Join(env.workspace, "organization-place-source")
	writeDirectPlaceSourceTree(t, placeRoot, map[string]string{
		"resources/herdr-app/mod/optional-addon/agent-marketplace.yaml": directPlacePackageManifest("herdr-app", "optional-addon"),
		"resources/herdr-app/mod/optional-addon/payload/guide.md":       "optional package\n",
		"resources/herdr-app/mod/required-addon/agent-marketplace.yaml": directPlacePackageManifest("herdr-app", "required-addon"),
		"resources/herdr-app/mod/required-addon/payload/guide.md":       "required package\n",
		"skills/shadow-control/SKILL.md":                               (Skill{Name: "shadow-control"}).SkillFile(),
	}, "")
	placeURL, err := filepath.Abs(placeRoot)
	if err != nil {
		t.Fatal(err)
	}
	ordinaryRoot := filepath.Join(env.workspace, "ordinary-source")
	ordinaryPath := filepath.Join(ordinaryRoot, "skills", "ordinary")
	if err := os.MkdirAll(ordinaryPath, 0o755); err != nil {
		t.Fatal(err)
	}
	ordinarySkill := (Skill{Name: "ordinary", Description: "Ordinary resource control"}).SkillFile()
	if err := os.WriteFile(filepath.Join(ordinaryPath, "SKILL.md"), []byte(ordinarySkill), 0o644); err != nil {
		t.Fatal(err)
	}
	ordinaryURL, err := filepath.Abs(ordinaryRoot)
	if err != nil {
		t.Fatal(err)
	}
	env.WriteOrgConfig(fmt.Sprintf(`apiVersion: agent-marketplace/v4
sources:
  optional: {directory: %q}
  required: {directory: %q}
resources:
  optional:
    include: [herdr-app.mod/optional-addon]
  required:
    include: [herdr-app.mod/required-addon]
    required: true
`, placeURL, placeURL))
	writeUserConfig := func(excludeSource bool) {
		t.Helper()
		directSource, directGroup := "", ""
		if excludeSource {
			directSource = fmt.Sprintf("  direct-exclusion: {directory: %q, source_harness: claude}\n", placeURL)
			directGroup = "  direct-exclusion:\n    exclude: [\"*\"]\n"
		}
		env.WriteFile("/root/.agents/config.yaml", fmt.Sprintf(`apiVersion: agent-marketplace/v4
targets: [factory, herdr-app]
sources:
  ordinary: {directory: %q}
%sresources:
  ordinary:
    include: [skill/ordinary]
%s`, ordinaryURL, directSource, directGroup))
	}
	writeUserConfig(false)

	canonicalHome, err := filepath.EvalSymlinks(env.home)
	if err != nil {
		t.Fatal(err)
	}
	herdrRoot := filepath.Join(canonicalHome, ".config", "herdr-app")
	if err := os.MkdirAll(herdrRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	for _, executable := range []string{"herdr-app", "direct-place-check"} {
		if err := os.WriteFile(filepath.Join(binDir, executable), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	commandEnv := directPlaceCommandEnv(t, env, binDir)
	initial := env.RunAMWithEnv(commandEnv, "sync")
	if initial.ExitCode != 0 {
		t.Fatalf("initial sync failed (exit %d):\n%s", initial.ExitCode, initial.Combined)
	}
	approved := runTargetPlaceConfirmation(t, env, commandEnv, "adapter", "trust", "herdr-app", "--json")
	var approval struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(approved, &approval); err != nil || approval.Status != "trusted" {
		t.Fatalf("target approval = %s, err=%v", approved, err)
	}
	synced := env.RunAMWithEnv(commandEnv, "sync")
	if synced.ExitCode != 0 {
		t.Fatalf("sync approved organization Place packages failed (exit %d):\n%s", synced.ExitCode, synced.Combined)
	}
	optionalPath := filepath.Join(herdrRoot, "mods", "optional-addon", "guide.md")
	requiredPath := filepath.Join(herdrRoot, "mods", "required-addon", "guide.md")
	ordinaryInstalled := filepath.Join(env.home, ".factory", "skills", "ordinary", "SKILL.md")
	for path, want := range map[string]string{
		optionalPath:      "optional package\n",
		requiredPath:      "required package\n",
		ordinaryInstalled: ordinarySkill,
	} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("initially installed %s = %q, %v", path, got, err)
		}
	}

	writeUserConfig(true)
	excludedSync := env.RunAMWithEnv(commandEnv, "sync")
	if excludedSync.ExitCode != 0 {
		t.Fatalf("sync with source-wide direct exclusion failed (exit %d):\n%s", excludedSync.ExitCode, excludedSync.Combined)
	}
	if _, err := os.Lstat(optionalPath); !os.IsNotExist(err) {
		t.Fatalf("excluded optional package remains installed: %v", err)
	}
	for path, want := range map[string]string{
		requiredPath:      "required package\n",
		ordinaryInstalled: ordinarySkill,
	} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("exclusion changed retained %s = %q, %v", path, got, err)
		}
	}
	check := env.RunAMWithEnv(commandEnv, "sync", "--check")
	if check.ExitCode != 0 {
		t.Fatalf("sync --check after source-wide direct exclusion failed (exit %d):\n%s", check.ExitCode, check.Combined)
	}

	writeUserConfig(false)
	shadowConfig := fmt.Sprintf(`apiVersion: agent-marketplace/v4
sources:
  shadow: {directory: %q, source_harness: claude}
resources:
  shadow:
    exclude: ["*"]
`, placeURL)
	env.WriteRepoConfig(shadowConfig)
	env.WriteLocalConfig(shadowConfig)
	shadowed := env.RunAMWithEnv(commandEnv, "sync")
	if shadowed.ExitCode != 0 {
		t.Fatalf("sync with repository and personal-local exclusions failed (exit %d):\n%s", shadowed.ExitCode, shadowed.Combined)
	}
	if got, err := os.ReadFile(optionalPath); err != nil || string(got) != "optional package\n" {
		t.Fatalf("repository or personal-local exclusions suppressed machine Place package: %q, %v", got, err)
	}
	if got, err := os.ReadFile(ordinaryInstalled); err != nil || string(got) != ordinarySkill {
		t.Fatalf("repository or personal-local exclusions changed the ordinary resource: %q, %v", got, err)
	}
	check = env.RunAMWithEnv(commandEnv, "sync", "--check")
	if check.ExitCode != 0 {
		t.Fatalf("sync --check with repository and personal-local exclusions failed (exit %d):\n%s", check.ExitCode, check.Combined)
	}
}

// spec: target-profile-place/direct-register-packages-refuse-sync-and-check
func TestDirectPlaceRegisterRefusesSyncAndCheck(t *testing.T) {
	for _, sourceKind := range []string{"directory", "git"} {
		t.Run(sourceKind, func(t *testing.T) {
			env := newEnv(t)
			env.InitGitRepo()

			profile := `apiVersion: agent-marketplace.io/adapter/v1
id: invented-app
label: Invented App
platforms: [macos, linux]
roots:
  user:
    override: INVENTED_APP_HOME
    default:
      macos: {base: home, path: .config/invented-app}
      linux: {base: home, path: .config/invented-app}
    allowed_bases: [home, xdg-config]
host: {executable: invented-app-host}
kinds:
  extension:
    deliver: register
    identity: {file: registration.json, format: json, field: id}
    register: [invented-app-host, register, --id, "{id}", --path, "{path}"]
    unregister: [invented-app-host, unregister, "{id}"]
    inventory: {command: [invented-app-host, inventory], items: items, id: id, path: path}
`
			files := map[string]string{
				"adapters/invented-app.yaml": profile,
				"resources/invented-app/extension/sample/agent-marketplace.yaml": `adapter_id: invented-app
kind: invented-app/extension
name: sample
files:
  - source_path: registration.json
    destination_path: registration.json
`,
				"resources/invented-app/extension/sample/payload/registration.json": `{"id":"sample"}`,
			}
			sourceRoot := filepath.Join(env.workspace, "direct-register-source")
			source := ""
			if sourceKind == "directory" {
				writeDirectPlaceSourceTree(t, sourceRoot, files, "")
				sourceURL, err := filepath.Abs(sourceRoot)
				if err != nil {
					t.Fatal(err)
				}
				source = fmt.Sprintf("direct: {directory: %q}", sourceURL)
			} else {
				gitFiles := make(map[string]string, len(files))
				for name, content := range files {
					gitFiles[filepath.ToSlash(filepath.Join("nested-registry", filepath.FromSlash(name)))] = content
				}
				gitURL := env.CreateBareRepo("direct-register", gitFiles)
				source = fmt.Sprintf("direct: {git: %q, ref: main, path: nested-registry}", gitURL)
			}
			env.WriteFile("/root/.agents/config.yaml", fmt.Sprintf(`apiVersion: agent-marketplace/v4
targets: [invented-app]
sources:
  %s
resources:
  direct:
    include:
      - adapter/invented-app
      - invented-app.extension/sample
`, source))

			canonicalHome, err := filepath.EvalSymlinks(env.home)
			if err != nil {
				t.Fatal(err)
			}
			targetRoot := filepath.Join(canonicalHome, ".config", "invented-app")
			if err := os.MkdirAll(targetRoot, 0o700); err != nil {
				t.Fatal(err)
			}
			binDir := t.TempDir()
			host := filepath.Join(binDir, "invented-app-host")
			marker := filepath.Join(env.home, "host-invoked")
			markerLiteral := "'" + strings.ReplaceAll(marker, "'", "'\"'\"'") + "'"
			hostScript := "#!/bin/sh\n" +
				"set -eu\n" +
				"printf invoked >> " + markerLiteral + "\n" +
				"case \"$1\" in\n" +
				"inventory) printf '{\"items\":[]}\\n' ;;\n" +
				"register|unregister) exit 0 ;;\n" +
				"*) exit 91 ;;\n" +
				"esac\n"
			if err := os.WriteFile(host, []byte(hostScript), 0o700); err != nil {
				t.Fatal(err)
			}
			commandEnv := directPlaceCommandEnv(t, env, binDir)
			commandEnv["INVENTED_APP_HOME"] = targetRoot
			if sourceKind == "git" {
				locked := env.RunAMWithEnv(commandEnv, "lock", "--scope", "user")
				if locked.ExitCode != 0 {
					t.Fatalf("warm direct Git lock failed (exit %d):\n%s", locked.ExitCode, locked.Combined)
				}
			}
			approval := runTargetPlaceConfirmation(t, env, commandEnv, "adapter", "trust", "invented-app", "--json")
			var result struct {
				Status string `json:"status"`
			}
			if err := json.Unmarshal(approval, &result); err != nil || result.Status != "trusted" {
				t.Fatalf("target approval = %s, err=%v", approval, err)
			}
			if _, err := os.Lstat(marker); !os.IsNotExist(err) {
				t.Fatalf("host was invoked during approval: %v", err)
			}

			canonicalRoot, err := filepath.EvalSymlinks(targetRoot)
			if err != nil {
				t.Fatal(err)
			}
			stateRoot := filepath.Join(canonicalHome, ".local", "state", "agent-marketplace")
			ownershipPath := filepath.Join(stateRoot, "ownership", rootkey.ForCanonicalRoot(canonicalRoot), "state.json")
			targetBefore := directRegisterDirEntries(t, targetRoot)
			if len(targetBefore) != 0 {
				t.Fatalf("target root after approval is not empty: %v", targetBefore)
			}
			packagesPath := filepath.Join(stateRoot, "packages")
			packagesBefore := directRegisterDirEntries(t, packagesPath)
			dependenciesPath := filepath.Join(stateRoot, "dependencies")
			dependenciesBefore := directRegisterDirEntries(t, dependenciesPath)
			ownershipBefore := captureRegisterFile(t, ownershipPath)
			if ownershipBefore.exists {
				t.Fatalf("approval unexpectedly published ownership: %#v", ownershipBefore)
			}
			locator := "invented-app.extension/sample"
			for _, command := range [][]string{{"sync"}, {"sync", "--check"}} {
				run := env.RunAMWithEnv(commandEnv, command...)
				if run.ExitCode == 0 || !strings.Contains(run.Combined, "target.place.direct-register-unsupported") ||
					!strings.Contains(run.Combined, locator) {
					t.Fatalf("%s refusal = exit %d:\n%s", strings.Join(command, " "), run.ExitCode, run.Combined)
				}
				if _, err := os.Lstat(marker); !os.IsNotExist(err) {
					t.Fatalf("%s invoked the target host: %v", strings.Join(command, " "), err)
				}
				if targetAfter := directRegisterDirEntries(t, targetRoot); !sameDirectRegisterEntries(targetBefore, targetAfter) {
					t.Fatalf("%s changed target contents: before=%v after=%v",
						strings.Join(command, " "), targetBefore, targetAfter)
				}
				if ownershipAfter := captureRegisterFile(t, ownershipPath); !sameRegisterFile(ownershipBefore, ownershipAfter) {
					t.Fatalf("%s changed register ownership: before=%#v after=%#v",
						strings.Join(command, " "), ownershipBefore, ownershipAfter)
				}
				if packagesAfter := directRegisterDirEntries(t, packagesPath); !sameDirectRegisterEntries(packagesBefore, packagesAfter) {
					t.Fatalf("%s changed register generations: before=%v after=%v",
						strings.Join(command, " "), packagesBefore, packagesAfter)
				}
				if dependenciesAfter := directRegisterDirEntries(t, dependenciesPath); !sameDirectRegisterEntries(dependenciesBefore, dependenciesAfter) {
					t.Fatalf("%s changed dependency journals: before=%v after=%v",
						strings.Join(command, " "), dependenciesBefore, dependenciesAfter)
				}
			}
		})
	}
}

func directRegisterDirEntries(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read directory %s: %v", root, err)
	}
	out := make([]string, len(entries))
	for i, entry := range entries {
		out[i] = entry.Name()
	}
	return out
}

func sameDirectRegisterEntries(left, right []string) bool {
	return strings.Join(left, "\x00") == strings.Join(right, "\x00")
}

func directPlaceCommandEnv(t *testing.T, env *Env, binDir string) map[string]string {
	t.Helper()
	home, err := filepath.EvalSymlinks(env.home)
	if err != nil {
		t.Fatal(err)
	}
	stateHome := filepath.Join(home, ".local", "state")
	configHome := filepath.Join(home, ".config")
	for _, directory := range []string{stateHome, configHome} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(stateHome, "agent-marketplace"), 0o700); err != nil {
		t.Fatal(err)
	}
	stateHome, err = filepath.EvalSymlinks(stateHome)
	if err != nil {
		t.Fatal(err)
	}
	configHome, err = filepath.EvalSymlinks(configHome)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"PATH":            strings.Join([]string{binDir, env.path}, string(os.PathListSeparator)),
		"XDG_STATE_HOME":  stateHome,
		"XDG_CONFIG_HOME": configHome,
	}
}
