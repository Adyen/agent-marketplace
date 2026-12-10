package main

import (
	"github.com/Adyen/agent-marketplace/internal/config"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// configContainsSkill reports whether any registry entry in cfg includes the
// named skill. Used in place of the removed cfg.Skills.Include field.
func configContainsSkill(cfg *config.Config, name string) bool {
	if cfg == nil {
		return false
	}
	for _, entry := range cfg.Registries {
		if containsStr(entry.Skills.Include, name) {
			return true
		}
	}
	return false
}

// TestInstallThenRemove_RepoScope verifies the complete lifecycle for the
// default (repo) scope: install writes to repo config, sync creates symlink,
// remove deletes from repo config and de-syncs.
func TestInstallThenRemove_RepoScope(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createV4GitRegistry(t, "repo-scope.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle", nil)
	commitAndPushAll(t, working, "setup")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  registry:
    git: `+origin+`
    ref: main
`)
	withWorkingDir(t, repoRoot)

	// Install — should write to repo config.
	if out, err := executeCommand("install", "--scope", "repo", "vm-lifecycle"); err != nil {
		t.Fatalf("install failed: %v\n%s", err, out)
	}

	repoCfg, _ := config.LoadRepoConfig()
	if repoCfg == nil || !configContainsSkill(repoCfg, "vm-lifecycle") {
		t.Fatalf("expected vm-lifecycle in repo config registry skills after install, got %v", repoCfg)
	}

	if _, err := os.Stat(filepath.Join(repoRoot, ".factory", "skills", "vm-lifecycle", "SKILL.md")); err != nil {
		t.Fatalf("factory skill missing after sync (CI limitation): %v", err)
	}

	// Remove — should delete from repo config and de-sync.
	if out, err := executeCommand("remove", "vm-lifecycle"); err != nil {
		t.Fatalf("remove failed: %v\n%s", err, out)
	}

	repoCfg2, _ := config.LoadRepoConfig()
	if repoCfg2 != nil && configContainsSkill(repoCfg2, "vm-lifecycle") {
		t.Fatalf("expected vm-lifecycle removed from repo config, got %v", repoCfg2.Registries)
	}

	assertFactorySkillAbsent(t, repoRoot, "vm-lifecycle")
}

// TestInstallThenRemove_UserScope verifies install --scope user → remove --scope user
// writes to and cleans up ~/.agents/config.yaml, not the repo config.
func TestInstallThenRemove_UserScope(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createV4GitRegistry(t, "user-scope.git")
	writeSkill(t, working, "secret-scan", "Secret scanning", nil)
	commitAndPushAll(t, working, "setup")

	writeConfig(t, filepath.Join(homeDir, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  registry:
    git: `+origin+`
    ref: main
`)
	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  registry:
    git: `+origin+`
    ref: main
`)
	withWorkingDir(t, repoRoot)

	if out, err := executeCommand("install", "--scope", "user", "secret-scan"); err != nil {
		t.Fatalf("install --scope user failed: %v\n%s", err, out)
	}

	globalCfg, _ := config.LoadGlobalConfig()
	if globalCfg == nil || !configContainsSkill(globalCfg, "secret-scan") {
		t.Fatalf("expected secret-scan in global config registry skills after install --scope user")
	}

	if out, err := executeCommand("remove", "--scope", "user", "secret-scan"); err != nil {
		t.Fatalf("remove --scope user failed: %v\n%s", err, out)
	}

	globalCfg2, _ := config.LoadGlobalConfig()
	if globalCfg2 != nil && configContainsSkill(globalCfg2, "secret-scan") {
		t.Fatalf("expected secret-scan removed from global config after remove --scope user")
	}

	// Repo config must never have been touched.
	repoCfg, _ := config.LoadRepoConfig()
	if repoCfg != nil && configContainsSkill(repoCfg, "secret-scan") {
		t.Fatal("secret-scan should never appear in repo config")
	}
}

func TestRemoveFromFlagRemovesNamedResourceFromAdHocRegistry(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createV4GitRegistry(t, "from-registry.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle", nil)
	writeSkill(t, working, "k8s-onboarding", "Kubernetes onboarding", nil)
	commitAndPushAll(t, working, "setup")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources: {}
`)
	withWorkingDir(t, repoRoot)

	// Install via --from.
	if out, err := executeCommand("install", "--scope", "repo", "--from", origin, "--ref", "main"); err != nil {
		t.Fatalf("install --from failed: %v\n%s", err, out)
	}

	// Remove one resource via --from.
	out, err := executeCommand("remove", "vm-lifecycle", "--from", origin)
	if err != nil {
		t.Fatalf("remove --from failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Removed vm-lifecycle") {
		t.Fatalf("expected remove output, got %q", out)
	}
}

func TestRemoveFromFlagUsesResolvedKindNotFlagDefault(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createV4GitRegistry(t, "from-registry.git")
	writeSkill(t, working, "deploy-helper", "Deploy helper", nil)
	writeSubagent(t, working, "worker-generic", "Worker", []string{"Read"})
	commitAndPushAll(t, working, "setup")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources: {}
`)
	withWorkingDir(t, repoRoot)

	// Install the subagent explicitly via --from --kind subagent.
	if out, err := executeCommand("install", "--scope", "repo", "worker-generic", "--from", origin, "--ref", "main", "--kind", "subagent"); err != nil {
		t.Fatalf("install --from --kind subagent failed: %v\n%s", err, out)
	}

	// Remove the subagent WITHOUT --kind. The resolved kind (subagent)
	// must be used, not the flag default (skill).
	out, err := executeCommand("remove", "worker-generic", "--from", origin)
	if err != nil {
		t.Fatalf("remove --from subagent failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Removed worker-generic") {
		t.Fatalf("expected remove output, got %q", out)
	}

	// Verify the subagent is no longer in the include list.
	repoCfg, _ := config.LoadRepoConfig()
	if repoCfg == nil {
		t.Fatal("expected repo config to exist")
	}
	for _, entry := range repoCfg.Registries {
		for _, inc := range entry.Subagents.Include {
			if inc == "worker-generic" {
				t.Fatalf("expected worker-generic removed from subagents include, still present")
			}
		}
	}
}
