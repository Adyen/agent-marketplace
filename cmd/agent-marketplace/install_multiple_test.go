package main

import (
	"context"
	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/lifecycle"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func setupMultiNameInstall(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	return home
}

func multiNameRepo(t *testing.T, configBody string) string {
	t.Helper()
	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), configBody)
	withWorkingDir(t, repoRoot)
	return repoRoot
}

func stubDependencyCommit(t *testing.T, inspect func(desired []dependencytxn.DesiredFile)) *int {
	t.Helper()
	calls := new(int)
	originalCommit := lifecycle.CommitDependencyTransaction
	lifecycle.CommitDependencyTransaction = func(ctx context.Context, stateDir string, desired []dependencytxn.DesiredFile, options ...dependencytxn.Option) (dependencytxn.Result, error) {
		*calls++
		if inspect != nil {
			inspect(desired)
		}
		return originalCommit(ctx, stateDir, desired, options...)
	}
	t.Cleanup(func() { lifecycle.CommitDependencyTransaction = originalCommit })
	return calls
}

// spec: resource-installation/install-several-names-from-configured-sources
// spec: resource-installation/repeated-names-are-deduplicated
func TestInstallMultipleNamesFromConfiguredSources(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	setupMultiNameInstall(t)
	origin, working := createBareRepoWithWorkingClone(t, "multi-configured.git")
	writeSkill(t, working, "alpha", "Alpha", nil)
	writeSkill(t, working, "beta", "Beta", nil)
	writeSkill(t, working, "gamma", "Gamma", nil)
	commitAndPushAll(t, working, "add skills")

	repoRoot := multiNameRepo(t, `
apiVersion: agent-marketplace/v4
sources:
  hosted: {git: file://`+origin+`, ref: main}
resources:
  hosted: [skill/gamma]
`)

	output, err := executeCommand("install", "--scope", "repo", "beta", "alpha", "beta")
	if err != nil {
		t.Fatalf("install beta alpha beta: %v\n%s", err, output)
	}
	if output != "Installed beta, alpha in this repo\n" {
		t.Fatalf("unexpected output %q", output)
	}
	cfg, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatalf("load repo config: %v", err)
	}
	if got := cfg.Registries[0].Skills.Include; !slices.Equal(got, []string{"alpha", "beta", "gamma"}) {
		t.Fatalf("runtime include = %#v, want all three selections", got)
	}
	authored, err := config.LoadV4ConfigFromPath(filepath.Join(repoRoot, ".agents", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var locators []string
	for _, request := range authored.Groups["hosted"].Include {
		locators = append(locators, request.Locator)
	}
	if !slices.Equal(locators, []string{"skill/gamma", "skill/beta", "skill/alpha"}) {
		t.Fatalf("authored include = %#v, want unrelated gamma retained and deduped first-request order", locators)
	}
	for _, name := range []string{"alpha", "beta", "gamma"} {
		assertSymlinkTarget(t, filepath.Join(repoRoot, ".agents", "skills", name), filepath.Join(cache.RegistryCachePath(origin, "main"), name))
	}
}

// spec: resource-installation/collections-and-explicit-resources-share-a-batch
func TestInstallMultipleCollectionAndResource(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	setupMultiNameInstall(t)
	origin, working := createBareRepoWithWorkingClone(t, "multi-collection.git")
	writeSkillRequiring(t, working, "needy", "Needy", []string{"mcp:ghost"})
	writeSkill(t, working, "quiet", "Quiet", nil)
	writeSkill(t, working, "extra", "Extra", nil)
	writeSkillRequiring(t, working, "stray", "Stray", []string{"mcp:ghost"})
	writeCollection(t, working, "bundle", `
apiVersion: agent-marketplace/v1
kind: Collection
name: bundle
version: 1.0.0
description: Bundle
skills:
  - name: needy
  - name: quiet
`)
	commitAndPushAll(t, working, "add collection")

	repoRoot := multiNameRepo(t, `
apiVersion: agent-marketplace/v4
sources:
  hosted: {git: file://`+origin+`, ref: main}
`)

	output, err := executeCommand("install", "--scope", "repo", "bundle", "extra")
	if err != nil {
		t.Fatalf("install bundle extra: %v\n%s", err, output)
	}
	if strings.Contains(output, "Installed collection") {
		t.Fatalf("batch reported singleton collection output: %q", output)
	}
	if !strings.Contains(output, "extra") {
		t.Fatalf("install output missing explicit name: %q", output)
	}
	if !strings.Contains(output, `"needy" requires mcp "ghost"`) {
		t.Fatalf("expected prerequisite warning for member needy, got:\n%s", output)
	}
	if strings.Contains(output, "stray") {
		t.Fatalf("warning leaked unrequested stray resource: %q", output)
	}
	for _, name := range []string{"needy", "quiet", "extra"} {
		assertSymlinkTarget(t, filepath.Join(repoRoot, ".agents", "skills", name), filepath.Join(cache.RegistryCachePath(origin, "main"), name))
	}
	if _, err := os.Lstat(filepath.Join(repoRoot, ".factory", "skills", "stray")); !os.IsNotExist(err) {
		t.Fatalf("unrequested stray materialized: %v", err)
	}
}

// spec: resource-installation/explicit-batch-names-clear-matching-exclusions
func TestInstallMultipleClearsLocalExcludes(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	setupMultiNameInstall(t)
	origin, working := createBareRepoWithWorkingClone(t, "multi-exclude.git")
	writeSkill(t, working, "exone", "Excluded one", nil)
	writeSkill(t, working, "extwo", "Excluded two", nil)
	writeSkill(t, working, "keep", "Kept excluded", nil)
	commitAndPushAll(t, working, "add skills")

	repoRoot := multiNameRepo(t, `
apiVersion: agent-marketplace/v4
sources:
  hosted: {git: file://`+origin+`, ref: main}
resources:
  hosted: {all: true}
`)
	localConfig := filepath.Join(repoRoot, ".agents", "config.local.yaml")
	writeFile(t, localConfig, "apiVersion: agent-marketplace/v4\nsources:\n  hosted: {git: file://"+origin+", ref: main}\nresources:\n  hosted: {exclude: [skill/exone, skill/extwo, skill/keep]}\n")

	output, err := executeCommand("install", "exone", "extwo")
	if err != nil {
		t.Fatalf("install exone extwo: %v\n%s", err, output)
	}
	localBytes, err := os.ReadFile(localConfig)
	if err != nil {
		t.Fatalf("read local config: %v", err)
	}
	if strings.Contains(string(localBytes), "exone") || strings.Contains(string(localBytes), "extwo") {
		t.Fatalf("requested excludes not cleared:\n%s", localBytes)
	}
	if !strings.Contains(string(localBytes), "keep") {
		t.Fatalf("unrelated exclude removed:\n%s", localBytes)
	}
	for _, name := range []string{"exone", "extwo"} {
		assertSymlinkTarget(t, filepath.Join(repoRoot, ".agents", "skills", name), filepath.Join(cache.RegistryCachePath(origin, "main"), name))
	}
	if _, err := os.Lstat(filepath.Join(repoRoot, ".factory", "skills", "keep")); !os.IsNotExist(err) {
		t.Fatalf("still-excluded keep materialized: %v", err)
	}
}

// spec: resource-installation/invalid-later-name-preserves-installation-state
func TestInstallMultipleScopeIneligibleLaterNamePublishesNothing(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := setupMultiNameInstall(t)
	origin, working := createBareRepoWithWorkingClone(t, "multi-scope.git")
	writeSkill(t, working, "good", "Good", nil)
	commitAndPushAll(t, working, "add skills")

	repoRoot := multiNameRepo(t, `
apiVersion: agent-marketplace/v4
sources:
  hosted: {git: file://`+origin+`, ref: main}
  local: {directory: ./plugins/local}
`)
	writeFile(t, filepath.Join(repoRoot, "plugins", "local", "skills", "local-skill", "SKILL.md"), "---\nname: local-skill\ndescription: Local\n---\n")

	userConfig := filepath.Join(home, ".agents", "config.yaml")
	userBefore, _ := os.ReadFile(userConfig)
	commits := stubDependencyCommit(t, nil)
	before := ownedCommandSnapshot(t, repoRoot)

	output, err := executeCommand("install", "--scope", "user", "good", "local-skill")
	if err == nil || !strings.Contains(err.Error(), "global config") {
		t.Fatalf("install --scope user good local-skill error = %v, output %q; want scope refusal", err, output)
	}
	if *commits != 0 {
		t.Fatalf("failed batch published %d dependency transaction(s)", *commits)
	}
	if after := ownedCommandSnapshot(t, repoRoot); !reflect.DeepEqual(before, after) {
		t.Fatal("scope-ineligible batch changed repository state")
	}
	if after, _ := os.ReadFile(userConfig); !reflect.DeepEqual(userBefore, after) {
		t.Fatal("scope-ineligible batch changed user config")
	}
	requireNoInstallStaging(t)
}

// spec: resource-installation/incompatible-batch-arguments-are-rejected-before-writes
func TestInstallMultipleRejectsSpecialArgumentBatches(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	reject := []struct {
		name  string
		flags map[string]string
		args  []string
	}{
		{name: "locator last", args: []string{"plain", "pub:reg/skill/thing"}},
		{name: "locator first", args: []string{"pub:reg/skill/thing", "plain"}},
		{name: "browser locator", args: []string{"https://market.example/r/reg/skill/thing", "plain"}},
		{name: "endpoint url", args: []string{"plain", "https://market.example"}},
		{name: "from locator", flags: map[string]string{"from": "https://registry.example/repo.git"}, args: []string{"plain", "pub:reg/skill/thing"}},
		{name: "marketplace flag", flags: map[string]string{"marketplace": "public"}, args: []string{"pub:reg/skill/thing", "pub:reg/skill/other"}},
		{name: "as flag", flags: map[string]string{"as": "alias-name"}, args: []string{"a", "b"}},
		{name: "yes flag", flags: map[string]string{"yes": "true"}, args: []string{"a", "b"}},
		{name: "accept-risk flag", flags: map[string]string{"accept-risk": "true"}, args: []string{"a", "b"}},
		{name: "all with names", flags: map[string]string{"all": "true"}, args: []string{"a", "b"}},
		{name: "tag with names", flags: map[string]string{"tag": "security"}, args: []string{"a", "b"}},
	}
	for _, tc := range reject {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			cmd := newInstallCmd()
			for flag, value := range tc.flags {
				if err := cmd.Flags().Set(flag, value); err != nil {
					t.Fatal(err)
				}
			}
			if err := cmd.Args(cmd, tc.args); err == nil {
				t.Fatalf("validation accepted %v", tc.args)
			}
		})
	}
	accept := []struct {
		name  string
		flags map[string]string
		args  []string
	}{
		{name: "two names", args: []string{"a", "b"}},
		{name: "from batch", flags: map[string]string{"from": "https://registry.example/repo.git"}, args: []string{"a", "b", "c"}},
		{name: "from no names", flags: map[string]string{"from": "https://registry.example/repo.git"}},
		{name: "single name", args: []string{"a"}},
	}
	for _, tc := range accept {
		t.Run("accept/"+tc.name, func(t *testing.T) {
			cmd := newInstallCmd()
			for flag, value := range tc.flags {
				if err := cmd.Flags().Set(flag, value); err != nil {
					t.Fatal(err)
				}
			}
			if err := cmd.Args(cmd, tc.args); err != nil {
				t.Fatalf("validation rejected %v: %v", tc.args, err)
			}
		})
	}
}
