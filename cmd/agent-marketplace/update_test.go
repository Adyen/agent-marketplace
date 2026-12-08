package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/lifecycle"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

func TestUpdateCommandRefreshesPinnedRefsAndSyncsWithoutChangingConfig(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "example-infra-skills.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v1", []string{"openstack"})
	commitAndPushAll(t, working, "Add infra skills v1")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	writeConfig(t, configPath, `
apiVersion: agent-marketplace/v4
sources:
  infra:
    git: file://`+origin+`
    ref: main
resources:
  infra:
    include: [skill/vm-lifecycle]
`)

	withWorkingDir(t, repoRoot)

	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("expected initial sync to succeed: %v\n%s", err, output)
	}

	beforeConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("expected config to be readable before update: %v", err)
	}
	beforeLock := readLockDocument(t, filepath.Join(repoRoot, ".agents", "lock.yaml"))

	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v2", []string{"openstack"})
	commitAndPushAll(t, working, "Update infra skills")

	output, err := executeCommand("update")
	if err != nil {
		t.Fatalf("expected update command to succeed: %v\n%s", err, output)
	}

	afterConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("expected config to be readable after update: %v", err)
	}

	if string(afterConfig) != string(beforeConfig) {
		t.Fatalf("expected update without --bump to keep config unchanged\nbefore:\n%s\nafter:\n%s", beforeConfig, afterConfig)
	}

	afterLock := readLockDocument(t, filepath.Join(repoRoot, ".agents", "lock.yaml"))
	if len(beforeLock.Registries) != 1 || len(afterLock.Registries) != 1 || beforeLock.Registries[0].Commit == afterLock.Registries[0].Commit {
		t.Fatalf("update did not advance exact lock: before=%+v after=%+v", beforeLock.Registries, afterLock.Registries)
	}
}

// spec: update-output/verbose-organization-pin-output-omits-owner-guidance
func TestUpdateSupportsV4GitSourcesWithTransientOrganizationMarketplace(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))

	server := newV4MarketplaceLockServer(t)
	defer server.Close()
	authority := t.TempDir()
	orgPath := filepath.Join(authority, "config.yaml")
	writeFile(t, orgPath, `apiVersion: agent-marketplace/v4
sources:
  hosted: {marketplace: `+server.URL+`}
resources:
  hosted: {include: [tools/skill/review]}
`)
	if err := os.Chmod(authority, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(authority, 0o700) })
	config.SetTestOrganizationConfigPath(t, orgPath)

	origin, working := createBareRepoWithWorkingClone(t, "awesome-ai.git")
	gitOrigin := "file://" + origin
	writeSkillAt(t, working, "teams/development/plugins/dev-engineering", "caveman", "Caveman")
	writeSkillAt(t, working, "teams/common/genai", "genai-architect", "Architect")
	writeSkillAt(t, working, "teams/platform-excellence/plugins/platform-monitoring", "adyen-runbook-builder", "Runbook")
	commitAndPushAll(t, working, "seed v4 sources")

	repo := filepath.Join(t.TempDir(), "repo")
	configPath := filepath.Join(repo, ".agents", "config.yaml")
	writeConfig(t, configPath, `apiVersion: agent-marketplace/v4
sources:
  awesome-ai:
    git: `+gitOrigin+`
    ref: main
    path: teams/development/plugins/dev-engineering
  awesome-ai-2:
    git: `+gitOrigin+`
    ref: main
    path: teams/common/genai
  awesome-ai-3:
    git: `+gitOrigin+`
    ref: main
    path: teams/platform-excellence/plugins/platform-monitoring/skills/adyen-runbook-builder
resources:
  awesome-ai:
    exclude: [skill/caveman]
  awesome-ai-2:
    include: [skill/genai-architect]
  awesome-ai-3:
    include: [skill/adyen-runbook-builder]
harnesses: [factory, windsurf]
`)
	withWorkingDir(t, repo)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}
	beforeConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(repo, ".agents", "lock.yaml")
	beforeLock := readLockDocument(t, lockPath)
	if len(beforeLock.Registries) != 1 || len(beforeLock.Registries[0].Roots) != 3 {
		t.Fatalf("initial lock does not represent all v4 sources: %#v", beforeLock.Registries)
	}

	writeSkillAt(t, working, "teams/common/genai", "genai-architect", "Architect v2")
	commitAndPushAll(t, working, "advance v4 sources")

	output, err := executeCommand("update", "--verbose")
	if err != nil {
		t.Fatalf("update: %v\n%s", err, output)
	}
	if !strings.Contains(output, "Organization-managed Marketplace pins: 1") || !strings.Contains(output, `"skill"/"review": not checked (organization-managed)`) {
		t.Fatalf("verbose update did not explain and list the organization pin:\n%s", output)
	}
	if strings.Contains(output, "Ask your organization config owner") {
		t.Fatalf("verbose update includes organization config owner guidance:\n%s", output)
	}
	afterConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterConfig, beforeConfig) {
		t.Fatalf("update changed authored v4 config:\nbefore:\n%s\nafter:\n%s", beforeConfig, afterConfig)
	}
	afterLock := readLockDocument(t, lockPath)
	if len(afterLock.Registries) != 1 || afterLock.Registries[0].Commit == beforeLock.Registries[0].Commit || len(afterLock.Registries[0].Roots) != 3 {
		t.Fatalf("update did not advance the shared repository while retaining all roots: before=%#v after=%#v", beforeLock.Registries, afterLock.Registries)
	}
	if _, err := os.Lstat(filepath.Join(authority, "lock.yaml")); !os.IsNotExist(err) {
		t.Fatalf("update wrote organization lock: %v", err)
	}
}

func TestUpdateCommandWithBumpUpdatesRepoConfigRefAndSyncsNewCache(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "example-infra-skills.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v1.0", []string{"openstack"})
	commitAndPushAll(t, working, "Add infra skills v1.0")
	createAndPushTag(t, working, "v1.0")

	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v1.1", []string{"openstack"})
	commitAndPushAll(t, working, "Add infra skills v1.1")
	createAndPushTag(t, working, "v1.1")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	writeConfig(t, configPath, `
apiVersion: agent-marketplace/v4
sources:
  infra:
    git: file://`+origin+`
    ref: v1.0
resources:
  infra:
    include: [skill/vm-lifecycle]
`)

	withWorkingDir(t, repoRoot)

	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("expected initial sync to succeed: %v\n%s", err, output)
	}

	assertSymlinkTarget(t, filepath.Join(repoRoot, ".agents", "skills", "vm-lifecycle"), filepath.Join(cache.RegistryCachePath(origin, "v1.0"), "skills", "vm-lifecycle"))

	originalConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	originalCommit := lifecycle.CommitDependencyTransaction
	transactionObserved := false
	lifecycle.CommitDependencyTransaction = func(ctx context.Context, stateDir string, desired []dependencytxn.DesiredFile, opts ...dependencytxn.Option) (dependencytxn.Result, error) {
		current, readErr := os.ReadFile(configPath)
		if readErr != nil || !bytes.Equal(current, originalConfig) {
			t.Fatalf("repo config changed before dependency transaction: %q, %v", current, readErr)
		}
		foundConfig, foundLock := false, false
		for _, file := range desired {
			foundConfig = foundConfig || filepath.Base(file.Path) == "config.yaml" && bytes.Contains(file.Bytes, []byte("ref: v1.1"))
			foundLock = foundLock || filepath.Base(file.Path) == "lock.yaml" && bytes.Contains(file.Bytes, []byte("ref: v1.1"))
		}
		transactionObserved = foundConfig && foundLock
		return originalCommit(ctx, stateDir, desired, opts...)
	}
	t.Cleanup(func() { lifecycle.CommitDependencyTransaction = originalCommit })

	output, err := executeCommand("update", "--bump")
	if err != nil {
		t.Fatalf("expected update --bump to succeed: %v\n%s", err, output)
	}
	if !transactionObserved {
		t.Fatal("update --bump did not commit config and lock in one transaction")
	}

	cfg, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatalf("expected updated repo config to load: %v", err)
	}

	if got, want := cfg.Registries[0].Ref, "v1.1"; got != want {
		t.Fatalf("expected bumped ref %q, got %q", want, got)
	}

	locked := readLockDocument(t, filepath.Join(repoRoot, ".agents", "lock.yaml"))
	if len(locked.Registries) != 1 || locked.Registries[0].Ref != "v1.1" {
		t.Fatalf("bumped lock = %+v, want ref v1.1", locked.Registries)
	}

}

func TestTargetedUpdateDoesNotMaterializeUnrelatedMovedBranch(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	targetOrigin, targetWorking := createBareRepoWithWorkingClone(t, "target-skills.git")
	writeSkill(t, targetWorking, "target", "Target v1", nil)
	commitAndPushAll(t, targetWorking, "target v1")
	unrelatedOrigin, unrelatedWorking := createBareRepoWithWorkingClone(t, "unrelated-skills.git")
	writeSkill(t, unrelatedWorking, "unrelated", "Unrelated v1", nil)
	commitAndPushAll(t, unrelatedWorking, "unrelated v1")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  target:
    git: file://`+targetOrigin+`
    ref: main
  unrelated:
    git: file://`+unrelatedOrigin+`
    ref: main
resources:
  target:
    include: [skill/target]
  unrelated:
    include: [skill/unrelated]
`)
	withWorkingDir(t, repoRoot)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}
	before := readLockDocument(t, filepath.Join(repoRoot, ".agents", "lock.yaml"))
	canonicalTarget, err := lifecycle.CanonicalRegistryURL(targetOrigin)
	if err != nil {
		t.Fatal(err)
	}
	canonicalUnrelated, err := lifecycle.CanonicalRegistryURL(unrelatedOrigin)
	if err != nil {
		t.Fatal(err)
	}
	var targetCommit, unrelatedCommit lockfile.GitOID
	for _, registry := range before.Registries {
		switch registry.URL {
		case canonicalTarget:
			targetCommit = registry.Commit
		case canonicalUnrelated:
			unrelatedCommit = registry.Commit
		}
	}
	if targetCommit == (lockfile.GitOID{}) || unrelatedCommit == (lockfile.GitOID{}) {
		t.Fatalf("initial lock missing registry: %+v", before.Registries)
	}

	writeSkill(t, targetWorking, "target", "Target v2", nil)
	commitAndPushAll(t, targetWorking, "target v2")
	writeSkill(t, unrelatedWorking, "target", "Transient collision", nil)
	commitAndPushAll(t, unrelatedWorking, "unrelated moved branch")

	output, err := executeCommand("update", "--registry", targetOrigin)
	if err != nil {
		t.Fatalf("targeted update loaded unrelated moved branch: %v\n%s", err, output)
	}
	after := readLockDocument(t, filepath.Join(repoRoot, ".agents", "lock.yaml"))
	for _, registry := range after.Registries {
		switch registry.URL {
		case canonicalTarget:
			if registry.Commit == targetCommit {
				t.Fatalf("selected lock did not advance from %v", targetCommit)
			}
		case canonicalUnrelated:
			if registry.Commit != unrelatedCommit {
				t.Fatalf("unrelated lock moved from %v to %v", unrelatedCommit, registry.Commit)
			}
		}
	}
}

func TestUpdateBumpHonorsScopeAndDirectTarget(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	targetOrigin, targetWorking := createBareRepoWithWorkingClone(t, "bump-target.git")
	writeSkill(t, targetWorking, "target", "Target v1", nil)
	commitAndPushAll(t, targetWorking, "target v1")
	createAndPushTag(t, targetWorking, "v1.0")
	writeSkill(t, targetWorking, "target", "Target v1.1", nil)
	commitAndPushAll(t, targetWorking, "target v1.1")
	createAndPushTag(t, targetWorking, "v1.1")

	otherOrigin, otherWorking := createBareRepoWithWorkingClone(t, "bump-other.git")
	writeSkill(t, otherWorking, "other", "Other v1", nil)
	commitAndPushAll(t, otherWorking, "other v1")
	createAndPushTag(t, otherWorking, "v1.0")
	writeSkill(t, otherWorking, "other", "Other v1.1", nil)
	commitAndPushAll(t, otherWorking, "other v1.1")
	createAndPushTag(t, otherWorking, "v1.1")

	repo := filepath.Join(t.TempDir(), "repo")
	repoConfig := filepath.Join(repo, ".agents", "config.yaml")
	writeConfig(t, repoConfig, "apiVersion: agent-marketplace/v4\nharnesses: [claude]\nsources:\n  target:\n    git: file://"+targetOrigin+"\n    ref: v1.0\n  other:\n    git: file://"+otherOrigin+"\n    ref: v1.0\nresources:\n  target:\n    include: [skill/target]\n  other:\n    include: [skill/other]\n")
	withWorkingDir(t, repo)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}
	beforeOther, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(beforeOther.Registries) != 2 {
		t.Fatalf("unexpected initial registries: %+v", beforeOther.Registries)
	}

	output, err := executeCommand("update", "--bump", "--scope", "repo", "--registry", targetOrigin, "--ref", "v1.0", "--path", ".", "--kind", "skill", "target")
	if err != nil {
		t.Fatalf("targeted bump: %v\n%s", err, output)
	}
	after, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatal(err)
	}
	refs := make(map[string]string)
	for _, registry := range after.Registries {
		refs[registry.URL] = registry.Ref
	}
	if got := refs["file://"+targetOrigin]; got != "v1.1" {
		t.Fatalf("target ref = %q, want v1.1", got)
	}
	if got := refs["file://"+otherOrigin]; got != "v1.0" {
		t.Fatalf("unrelated ref mutated by targeted bump: %q", got)
	}
}

func TestUpdateBumpHonorsUserScope(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	origin, working := createBareRepoWithWorkingClone(t, "bump-user.git")
	writeSkill(t, working, "user-target", "User v1", nil)
	commitAndPushAll(t, working, "user v1")
	createAndPushTag(t, working, "v1.0")
	writeSkill(t, working, "user-target", "User v1.1", nil)
	commitAndPushAll(t, working, "user v1.1")
	createAndPushTag(t, working, "v1.1")

	writeConfig(t, filepath.Join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nsources:\n  user:\n    git: file://"+origin+"\n    ref: v1.0\nresources:\n  user:\n    include: [skill/user-target]\n")
	repo := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repo, ".agents", "config.yaml"), "\nharnesses: [claude]\n")
	withWorkingDir(t, repo)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}

	output, err := executeCommand("update", "--bump", "--scope", "user", "--registry", origin, "--kind", "skill", "user-target")
	if err != nil {
		t.Fatalf("user targeted bump: %v\n%s", err, output)
	}
	globalCfg, err := config.LoadGlobalConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got := globalCfg.Registries[0].Ref; got != "v1.1" {
		t.Fatalf("user target ref = %q, want v1.1", got)
	}
}

func TestUpdateBumpHonorsLocalScope(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	localOrigin, localWorking := createBareRepoWithWorkingClone(t, "bump-local.git")
	writeSkill(t, localWorking, "local-target", "Local v1", nil)
	commitAndPushAll(t, localWorking, "local v1")
	createAndPushTag(t, localWorking, "v1.0")
	writeSkill(t, localWorking, "local-target", "Local v1.1", nil)
	commitAndPushAll(t, localWorking, "local v1.1")
	createAndPushTag(t, localWorking, "v1.1")

	repoOrigin, repoWorking := createBareRepoWithWorkingClone(t, "bump-local-other.git")
	writeSkill(t, repoWorking, "repo-target", "Repo v1", nil)
	commitAndPushAll(t, repoWorking, "repo v1")
	createAndPushTag(t, repoWorking, "v1.0")
	writeSkill(t, repoWorking, "repo-target", "Repo v1.1", nil)
	commitAndPushAll(t, repoWorking, "repo v1.1")
	createAndPushTag(t, repoWorking, "v1.1")

	repo := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repo, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [claude]\nsources:\n  repo:\n    git: file://"+repoOrigin+"\n    ref: v1.0\nresources:\n  repo:\n    include: [skill/repo-target]\n")
	localConfig := filepath.Join(repo, ".agents", "config.local.yaml")
	writeConfig(t, localConfig, "apiVersion: agent-marketplace/v4\nsources:\n  local:\n    git: file://"+localOrigin+"\n    ref: v1.0\nresources:\n  local:\n    include: [skill/local-target]\n")
	withWorkingDir(t, repo)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}

	output, err := executeCommand("update", "--bump", "--scope", "local", "--registry", localOrigin, "--kind", "skill", "local-target")
	if err != nil {
		t.Fatalf("local targeted bump: %v\n%s", err, output)
	}
	localCfg, err := config.LoadLocalConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got := localCfg.Registries[0].Ref; got != "v1.1" {
		t.Fatalf("local target ref = %q, want v1.1", got)
	}
	repoCfg, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got := repoCfg.Registries[0].Ref; got != "v1.0" {
		t.Fatalf("repo ref mutated by local-scoped bump: %q", got)
	}
}

func TestUpdateBumpSkipsOrganization(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	for _, tc := range []struct {
		name  string
		scope string
		layer string
	}{
		{name: "default", layer: "repo"},
		{name: "all", scope: "all", layer: "user"},
		{name: "local", scope: "local", layer: "local"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := canonicalTempDir(t)
			t.Setenv("HOME", home)
			t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
			t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
			stagingRoot := canonicalTempDir(t)
			t.Setenv("TMPDIR", stagingRoot)
			origin, working := createBareRepoWithWorkingClone(t, "org-bump.git")
			writeSkill(t, working, "target", "Target v1", nil)
			commitAndPushAll(t, working, "target v1")
			createAndPushTag(t, working, "v1.0")
			writeSkill(t, working, "target", "Target v1.1", nil)
			commitAndPushAll(t, working, "target v1.1")
			createAndPushTag(t, working, "v1.1")

			authority := canonicalTempDir(t)
			orgPath := filepath.Join(authority, "config.yaml")
			registryConfig := "apiVersion: agent-marketplace/v4\nsources:\n  target:\n    git: file://" + origin + "\n    ref: v1.0\nresources:\n  target:\n    include: [skill/target]\n"
			writeConfig(t, orgPath, registryConfig)
			orgBefore, err := os.ReadFile(orgPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(authority, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(authority, 0o700) })
			config.SetTestOrganizationConfigPath(t, orgPath)
			repo := filepath.Join(canonicalTempDir(t), "repo")
			configPath := filepath.Join(repo, ".agents", "config.yaml")
			lockPath := filepath.Join(repo, ".agents", "lock.yaml")
			writeConfig(t, configPath, "harnesses: [factory]\n")
			switch tc.layer {
			case "user":
				configPath = filepath.Join(home, ".agents", "config.yaml")
				lockPath = filepath.Join(home, ".agents", "lock.yaml")
			case "local":
				configPath = filepath.Join(repo, ".agents", "config.local.yaml")
				lockPath = filepath.Join(repo, ".agents", "lock.local.yaml")
			}
			writeConfig(t, configPath, registryConfig)
			withWorkingDir(t, repo)
			if output, err := executeCommand("sync"); err != nil {
				t.Fatalf("initial sync: %v\n%s", err, output)
			}
			beforeLock := readLockDocument(t, lockPath)
			if len(beforeLock.Registries) != 1 || beforeLock.Registries[0].Ref != "v1.0" {
				t.Fatalf("initial lock = %+v, want v1.0", beforeLock.Registries)
			}

			args := []string{"update", "--bump"}
			if tc.scope != "" {
				args = append(args, "--scope", tc.scope)
			}
			output, updateErr := executeCommand(args...)
			orgAfter, err := os.ReadFile(orgPath)
			if err != nil || !bytes.Equal(orgBefore, orgAfter) {
				t.Fatalf("organization config changed: %v\nbefore:\n%s\nafter:\n%s", err, orgBefore, orgAfter)
			}
			if _, err := os.Lstat(filepath.Join(authority, "lock.yaml")); !os.IsNotExist(err) {
				t.Fatalf("organization lock created: %v", err)
			}
			assertNoStagingResidue(t, stagingRoot)
			if updateErr != nil {
				t.Fatalf("update --bump: %v\n%s", updateErr, output)
			}
			afterConfig, err := os.ReadFile(configPath)
			if err != nil || !bytes.Contains(afterConfig, []byte("ref: v1.1")) {
				t.Fatalf("selected %s config did not bump: %s, %v", tc.layer, afterConfig, err)
			}
			afterLock := readLockDocument(t, lockPath)
			if len(afterLock.Registries) != 1 || afterLock.Registries[0].Ref != "v1.1" || afterLock.Registries[0].Commit == beforeLock.Registries[0].Commit {
				t.Fatalf("selected %s lock did not advance: %+v", tc.layer, afterLock.Registries)
			}
		})
	}
}

func TestScopedUpdateReconcilesMissingUnselectedWritableLayer(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	userOrigin, userWorking := createBareRepoWithWorkingClone(t, "user-missing-lock.git")
	repoOrigin, repoWorking := createBareRepoWithWorkingClone(t, "repo-update.git")
	writeSkill(t, userWorking, "user-skill", "User v1", nil)
	writeSkill(t, repoWorking, "repo-skill", "Repo v1", nil)
	commitAndPushAll(t, userWorking, "user v1")
	commitAndPushAll(t, repoWorking, "repo v1")
	writeConfig(t, filepath.Join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nsources:\n  user:\n    git: file://"+userOrigin+"\n    ref: main\n")
	repo := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repo, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nsources:\n  repo:\n    git: file://"+repoOrigin+"\n    ref: main\n")
	withWorkingDir(t, repo)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}
	userLockPath := filepath.Join(home, ".agents", "lock.yaml")
	repoLockPath := filepath.Join(repo, ".agents", "lock.yaml")
	repoBefore := readLockDocument(t, repoLockPath).Registries[0].Commit
	if err := os.Remove(userLockPath); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, repoWorking, "repo-skill", "Repo v2", nil)
	commitAndPushAll(t, repoWorking, "repo v2")

	output, err := executeCommand("update", "--scope", "repo")
	if err != nil {
		t.Fatalf("scoped update: %v\n%s", err, output)
	}
	userLock := readLockDocument(t, userLockPath)
	if len(userLock.Registries) != 1 {
		t.Fatalf("missing unselected user lock was not reconciled: %+v", userLock)
	}
	if got := readLockDocument(t, repoLockPath).Registries[0].Commit; got == repoBefore {
		t.Fatal("selected repo lock did not advance")
	}
}

func TestUpdateBumpWithSimpleTrailingInteger(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "example-infra-skills.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v1", []string{"openstack"})
	commitAndPushAll(t, working, "Add infra skills v1")
	createAndPushTag(t, working, "v1")

	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v2", []string{"openstack"})
	commitAndPushAll(t, working, "Add infra skills v2")
	createAndPushTag(t, working, "v2")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	writeConfig(t, configPath, `
apiVersion: agent-marketplace/v4
sources:
  infra:
    git: file://`+origin+`
    ref: v1
resources:
  infra:
    include: [skill/vm-lifecycle]
`)

	withWorkingDir(t, repoRoot)

	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("expected initial sync to succeed: %v\n%s", err, output)
	}

	output, err := executeCommand("update", "--bump")
	if err != nil {
		t.Fatalf("expected update --bump to succeed: %v\n%s", err, output)
	}

	cfg, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatalf("expected updated repo config to load: %v", err)
	}

	if got, want := cfg.Registries[0].Ref, "v2"; got != want {
		t.Fatalf("expected bumped ref %q, got %q", want, got)
	}
}

func TestUpdateBumpWithThreeSegmentSemver(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "example-infra-skills.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v1.0.0", []string{"openstack"})
	commitAndPushAll(t, working, "Add infra skills v1.0.0")
	createAndPushTag(t, working, "v1.0.0")

	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v1.0.1", []string{"openstack"})
	commitAndPushAll(t, working, "Add infra skills v1.0.1")
	createAndPushTag(t, working, "v1.0.1")

	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v1.1.0", []string{"openstack"})
	commitAndPushAll(t, working, "Add infra skills v1.1.0")
	createAndPushTag(t, working, "v1.1.0")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	writeConfig(t, configPath, `
apiVersion: agent-marketplace/v4
sources:
  infra:
    git: file://`+origin+`
    ref: v1.0.0
resources:
  infra:
    include: [skill/vm-lifecycle]
`)

	withWorkingDir(t, repoRoot)

	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("expected initial sync to succeed: %v\n%s", err, output)
	}

	output, err := executeCommand("update", "--bump")
	if err != nil {
		t.Fatalf("expected update --bump to succeed: %v\n%s", err, output)
	}

	cfg, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatalf("expected updated repo config to load: %v", err)
	}

	if got, want := cfg.Registries[0].Ref, "v1.0.1"; got != want {
		t.Fatalf("expected bumped ref %q, got %q (bump should stay within v1.0.* family)", want, got)
	}
}

func TestUpdateBumpDoesNotCrossMajorVersion(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "example-infra-skills.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v1.0", []string{"openstack"})
	commitAndPushAll(t, working, "Add infra skills v1.0")
	createAndPushTag(t, working, "v1.0")

	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v2.0", []string{"openstack"})
	commitAndPushAll(t, working, "Add infra skills v2.0")
	createAndPushTag(t, working, "v2.0")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	writeConfig(t, configPath, `
apiVersion: agent-marketplace/v4
sources:
  infra:
    git: file://`+origin+`
    ref: v1.0
resources:
  infra:
    include: [skill/vm-lifecycle]
`)

	withWorkingDir(t, repoRoot)

	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("expected initial sync to succeed: %v\n%s", err, output)
	}

	beforeConfig, _ := os.ReadFile(configPath)

	output, err := executeCommand("update", "--bump")
	if err != nil {
		t.Fatalf("expected update --bump to succeed: %v\n%s", err, output)
	}

	afterConfig, _ := os.ReadFile(configPath)

	if string(afterConfig) != string(beforeConfig) {
		t.Fatalf("expected --bump not to cross major versions (v1.0 should stay, not jump to v2.0)\nbefore:\n%s\nafter:\n%s", beforeConfig, afterConfig)
	}
}

func TestUpdateBumpWithNonVersionRefDoesNothing(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "example-infra-skills.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle", []string{"openstack"})
	commitAndPushAll(t, working, "Add infra skills")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	writeConfig(t, configPath, `
apiVersion: agent-marketplace/v4
sources:
  infra:
    git: file://`+origin+`
    ref: main
resources:
  infra:
    include: [skill/vm-lifecycle]
`)

	withWorkingDir(t, repoRoot)

	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("expected initial sync to succeed: %v\n%s", err, output)
	}

	beforeConfig, _ := os.ReadFile(configPath)

	output, err := executeCommand("update", "--bump")
	if err != nil {
		t.Fatalf("expected update --bump to succeed: %v\n%s", err, output)
	}

	afterConfig, _ := os.ReadFile(configPath)

	if string(afterConfig) != string(beforeConfig) {
		t.Fatalf("expected --bump on non-version ref to keep config unchanged\nbefore:\n%s\nafter:\n%s", beforeConfig, afterConfig)
	}
}

// spec: resource-selection/ref-bumping-leaves-a-full-commit-pin-unchanged
func TestUpdateBumpLeavesFullCommitPinUnchanged(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	t.Setenv("HOME", t.TempDir())

	origin, working := createBareRepoWithWorkingClone(t, "pinned-infra.git")
	writeSkill(t, working, "vm-lifecycle", "Pinned content", nil)
	runGit(t, working, "add", ".")
	runGit(t, working, "commit", "-m", "pinned content")
	pinned := strings.TrimPrefix(gitHeadCommit(t, working), "sha1:")
	// The version pattern needs a trailing number; retry until the commit ID
	// ends in a decimal digit, which most IDs do.
	for attempt := 0; strings.TrimRight(pinned, "0123456789") == pinned; attempt++ {
		if attempt == 64 {
			t.Fatal("could not create a commit ID that ends in a digit")
		}
		runGit(t, working, "commit", "--allow-empty", "-m", "retry")
		pinned = strings.TrimPrefix(gitHeadCommit(t, working), "sha1:")
	}
	runGit(t, working, "push", "origin", "main")
	prefix := strings.TrimRight(pinned, "0123456789")
	// One digit longer than the commit's numeric suffix: numerically larger,
	// and too long for Git to read the tag name as an object ID.
	lookalike := prefix + strings.Repeat("9", len(pinned)-len(prefix)+1)

	writeSkill(t, working, "vm-lifecycle", "Lookalike tag content", nil)
	commitAndPushAll(t, working, "lookalike tag content")
	createAndPushTag(t, working, lookalike)
	// Control: an ordinary version ref of the same registry still bumps.
	createAndPushTag(t, working, "v0")
	createAndPushTag(t, working, "v1")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	writeConfig(t, configPath, `
apiVersion: agent-marketplace/v4
harnesses: [factory]
sources:
  pinned:
    git: file://`+origin+`
    ref: `+pinned+`
  versioned:
    git: file://`+origin+`
    ref: v0
resources:
  pinned:
    include: [skill/vm-lifecycle]
`)
	withWorkingDir(t, repoRoot)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}
	skillPath := filepath.Join(repoRoot, ".factory", "skills", "vm-lifecycle", "SKILL.md")
	beforeConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}

	output, err := executeCommand("update", "--bump")
	if err != nil {
		t.Fatalf("update --bump: %v\n%s", err, output)
	}
	if !strings.Contains(output, "refs bumped: 1\n") {
		t.Fatalf("control: the version ref was not bumped exactly once:\n%s", output)
	}
	afterConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	wantConfig := strings.Replace(string(beforeConfig), "ref: v0\n", "ref: v1\n", 1)
	if wantConfig == string(beforeConfig) || string(afterConfig) != wantConfig {
		t.Fatalf("update --bump must rewrite only the version ref\nbefore:\n%s\nafter:\n%s", beforeConfig, afterConfig)
	}
	locked := false
	for _, registry := range readLockDocument(t, filepath.Join(repoRoot, ".agents", "lock.yaml")).Registries {
		if registry.Ref == pinned {
			locked = true
			if registry.Commit.String() != "sha1:"+pinned {
				t.Fatalf("lock moved the commit pin to %s", registry.Commit)
			}
		}
	}
	if !locked {
		t.Fatalf("lock has no entry for the commit pin %s", pinned)
	}
	installed, err := os.ReadFile(skillPath)
	if err != nil || !strings.Contains(string(installed), "Pinned content") {
		t.Fatalf("installed skill changed: %v\n%s", err, installed)
	}
}

func TestUpdateCommandBlockedRegistryReturnsError(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
allowed_registries: []
sources:
  blocked:
    git: https://example.com/blocked.git
    ref: main
`)

	withWorkingDir(t, repoRoot)

	_, err := executeCommand("update")
	if err == nil {
		t.Fatal("expected update command to fail for blocked registry")
	}
	if !strings.Contains(err.Error(), "blocked by allowed_registries") {
		t.Fatalf("expected error to contain 'blocked by allowed_registries', got: %v", err)
	}
}

// spec: target-profile-place/consumer-config-and-cli-accept-dot-separated-scoped-kinds-without-percent-encoding
// spec: update-output/default-organization-pin-output-omits-owner-guidance
func TestUpdateCommandOutputIncludesMarketplaceDecisions(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	oldDigest := "sha256:" + strings.Repeat("a", 64)
	newDigest := "sha256:" + strings.Repeat("b", 64)
	result := &pipeline.UpdateResult{
		UpdatedRegistries: 2, Bumps: []pipeline.RefBump{{URL: "https://git.example/repo.git", OldRef: "v1", NewRef: "v2"}},
		UpdatedMarketplacePins: 1, SkippedMarketplacePins: 3,
		MarketplacePins: []pipeline.MarketplacePinUpdate{
			{Entry: config.MarketplaceEntry{URL: "https://market.example\nunsafe"}, OldPin: config.MarketplaceResourcePin{RegistryID: "src", Kind: "invented-app/mod", Name: "review", Digest: oldDigest}, NewPin: config.MarketplaceResourcePin{Digest: newDigest}, Updated: true},
			{Entry: config.MarketplaceEntry{URL: "https://market.example"}, OldPin: config.MarketplaceResourcePin{RegistryID: "src", Kind: "skill", Name: "unchanged"}, Skipped: true, Reason: "content digest unchanged"},
			{Entry: config.MarketplaceEntry{URL: "https://org.example"}, OldPin: config.MarketplaceResourcePin{RegistryID: "org", Kind: "skill", Name: "required"}, Source: config.Organization, Required: true, Skipped: true, Reason: "organization pin is required and managed externally"},
			{Entry: config.MarketplaceEntry{URL: "https://org.example"}, OldPin: config.MarketplaceResourcePin{RegistryID: "org", Kind: "collection", Name: "onboarding"}, Source: config.Organization, Required: true, Skipped: true, Reason: "organization pin is required and managed externally"},
		},
	}
	var out bytes.Buffer
	if err := writeUpdateOutput(&out, result, true, false); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"Configured registry entries: 2, refs bumped: 1\n",
		"Marketplace pins updated: 1\n",
		"Other Marketplace pins skipped: 1\n",
		"Organization-managed Marketplace pins: 2 (not checked for newer revisions; pins unchanged)\n",
		"Use `agent-marketplace update --verbose` to list organization-managed pins.\n",
		`"src"/"invented-app.mod"/"review"`,
		"updated \"" + oldDigest + "\" -> \"" + newDigest + "\"",
		"\"unchanged\": skipped (\"content digest unchanged\")",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("output missing %q: %s", want, text)
		}
	}
	if strings.Contains(text, "Ask your organization config owner") {
		t.Fatalf("default update includes organization config owner guidance: %q", text)
	}
	if strings.Contains(text, "\"required\"") || strings.Contains(text, "\"onboarding\"") || strings.Contains(text, "skipped (required)") {
		t.Fatalf("default output repeats organization pins: %q", text)
	}
	if strings.Contains(text, "unsafe\\n") || strings.ContainsAny(text, "\x00\x1b\r\t") {
		t.Fatalf("output contains unsafe terminal data: %q", text)
	}
	var preview bytes.Buffer
	if err := writeUpdateProposalSummary(&preview, result, true, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview.String(), `"src"/"invented-app.mod"/"review"`) {
		t.Fatalf("update preview does not display the scoped kind with dot syntax: %s", preview.String())
	}
}

// spec: update-output/missing-resource-is-kept-while-other-pins-update
// spec: update-output/lock-and-outputs-agree-after-a-partial-update
// spec: update-output/unusable-pinned-revision-remains-an-error
func TestUpdateCommandContinuesPastMissingMarketplacePin(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	server := newV4UpdateServer(t, "stay", "gone")
	writeConfig(t, filepath.Join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources:\n  mp: {marketplace: "+server.URL+"}\n")
	repo := t.TempDir()
	withWorkingDir(t, repo)
	for _, name := range []string{"stay", "gone"} {
		if output, err := executeCommand("install", "--scope", "repo", "tools/skill/"+name, "--marketplace", "mp", "--yes"); err != nil {
			t.Fatalf("install %s: %v\n%s", name, err, output)
		}
	}
	lockPath := filepath.Join(repo, ".agents", "lock.yaml")
	goneBefore := commandLockResource(t, lockPath, "gone")
	if goneBefore == nil {
		t.Fatal("user lock has no gone record after install")
	}

	server.setSkill(t, "stay", "stay body v2")
	server.resources["gone"].missing.Store(true)

	output, err := executeCommand("update")
	if err != nil {
		t.Fatalf("update failed with a usable pinned revision: %v\n%s", err, output)
	}
	if !strings.Contains(output, "Marketplace pins updated: 1") {
		t.Fatalf("update report did not include the eligible pin:\n%s", output)
	}
	for _, want := range []string{server.URL, "src/skill/gone", "pinned revision kept", "agent-marketplace remove gone"} {
		if !strings.Contains(output, want) {
			t.Fatalf("removed-resource warning does not name %q:\n%s", want, output)
		}
	}
	goneAfter := commandLockResource(t, lockPath, "gone")
	if goneAfter == nil || !reflect.DeepEqual(*goneAfter, *goneBefore) {
		t.Fatalf("missing pin lock entry changed: got %#v, want %#v", goneAfter, goneBefore)
	}
	stayAfter := commandLockResource(t, lockPath, "stay")
	latest := server.resources["stay"].revision.ContentDigest
	if stayAfter == nil || string(stayAfter.ContentDigest) != string(latest) {
		t.Fatalf("stay lock entry = %#v, want latest %s", stayAfter, latest)
	}

	checkOutput, checkErr := executeCommand("sync", "--check")
	if checkErr != nil || strings.Contains(checkOutput, "out of sync") {
		t.Fatalf("sync --check after partial update = (%v):\n%s", checkErr, checkOutput)
	}

	gonePath := filepath.Join(repo, ".factory", "skills", "gone", "SKILL.md")
	goneContent, err := os.ReadFile(gonePath)
	if err != nil {
		t.Fatal(err)
	}
	cache := marketplace.DefaultCache()
	for _, path := range []string{
		cache.MetadataPath(server.URL, string(goneBefore.RegistryID), "skill", "gone", string(goneBefore.ContentDigest)),
		cache.ArtifactPath(string(goneBefore.ArchiveDigest)),
		cache.PlaceholderArchivePath(string(goneBefore.ArchiveDigest)),
	} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	delete(server.resources, "gone")
	server.setSkill(t, "stay", "stay body v3")

	output, updateErr := executeCommand("update")
	if updateErr == nil {
		t.Fatalf("update with an unusable pinned revision succeeded:\n%s", output)
	}
	if !strings.Contains(output, "Marketplace pins updated: 1") {
		t.Fatalf("update report did not print before the unusable-pin error:\n%s", output)
	}
	for _, want := range []string{server.URL, "src/skill/gone", "agent-marketplace remove gone", "install the new name"} {
		if !strings.Contains(updateErr.Error(), want) {
			t.Fatalf("unusable-pin error %q does not name %q", updateErr.Error(), want)
		}
	}
	if after, readErr := os.ReadFile(gonePath); readErr != nil || !bytes.Equal(after, goneContent) {
		t.Fatalf("unusable pin changed installed bytes: %v, update error=%v\n%s", readErr, updateErr, output)
	}
	goneAfter = commandLockResource(t, lockPath, "gone")
	if goneAfter == nil || !reflect.DeepEqual(*goneAfter, *goneBefore) {
		t.Fatalf("unusable pin lock entry changed: got %#v, want %#v", goneAfter, goneBefore)
	}
	stayAfter = commandLockResource(t, lockPath, "stay")
	latest = server.resources["stay"].revision.ContentDigest
	if stayAfter == nil || string(stayAfter.ContentDigest) != string(latest) {
		t.Fatalf("stay lock entry = %#v, want latest %s after unusable-pin error", stayAfter, latest)
	}
}

// spec: update-output/cached-pinned-revision-is-usable
// spec: update-output/lock-and-outputs-agree-after-a-partial-update
// spec: update-output/missing-resource-preview-retains-state-and-reports-other-candidates
// spec: update-output/applied-diffs-retain-partial-update-behavior
func TestUpdateCacheOnlyRemovedMarketplacePinPassesSyncCheck(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	server := newV4UpdateServer(t, "stay", "gone")
	writeConfig(t, filepath.Join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources:\n  mp: {marketplace: "+server.URL+"}\n")
	repo := t.TempDir()
	withWorkingDir(t, repo)
	for _, name := range []string{"stay", "gone"} {
		if output, err := executeCommand("install", "--scope", "repo", "tools/skill/"+name, "--marketplace", "mp", "--yes"); err != nil {
			t.Fatalf("install %s: %v\n%s", name, err, output)
		}
	}
	lockPath := filepath.Join(repo, ".agents", "lock.yaml")
	goneBefore := commandLockResource(t, lockPath, "gone")
	if goneBefore == nil {
		t.Fatal("user lock has no gone record after install")
	}

	delete(server.resources, "gone")
	server.setSkill(t, "stay", "stay body v2")
	before := snapshotConsumerTree(t, repo)
	for _, args := range [][]string{nil, {"--include-diff"}} {
		output, err := updateDryRun(t, args...)
		if err != nil {
			t.Fatalf("update preview %v failed: %v\n%s", args, err, output)
		}
		for _, want := range []string{
			"Marketplace pins proposed for update: 1",
			"pinned revision kept",
			"agent-marketplace remove gone",
		} {
			if !strings.Contains(output, want) {
				t.Fatalf("update preview %v does not contain %q:\n%s", args, want, output)
			}
		}
		if len(args) > 0 && !strings.Contains(output, "+stay body v2") {
			t.Fatalf("update preview %v omitted the content diff:\n%s", args, output)
		}
		assertTreesIdentical(t, "consumer", before, snapshotConsumerTree(t, repo))
	}

	output, err := executeCommand("update", "--include-diff")
	if err != nil || !strings.Contains(output, "Marketplace pins updated: 1") ||
		!strings.Contains(output, "src/skill/gone") || !strings.Contains(output, "agent-marketplace remove gone") ||
		!strings.Contains(output, "+stay body v2") {
		t.Fatalf("update did not report the eligible pin and removal warning: %v\n%s", err, output)
	}
	goneAfter := commandLockResource(t, lockPath, "gone")
	if goneAfter == nil || !reflect.DeepEqual(*goneAfter, *goneBefore) {
		t.Fatalf("missing pin lock entry changed: got %#v, want %#v", goneAfter, goneBefore)
	}

	if checkOutput, checkErr := executeCommand("sync", "--check"); checkErr != nil || strings.Contains(checkOutput, "out of sync") {
		t.Fatalf("sync --check after cache-only partial update = (%v):\n%s", checkErr, checkOutput)
	}
}

func commandLockResource(t *testing.T, lockPath, name string) *lockfile.MarketplaceResourceLock {
	t.Helper()
	doc := readLockDocument(t, lockPath)
	for i := range doc.Marketplaces {
		for j := range doc.Marketplaces[i].Resources {
			if doc.Marketplaces[i].Resources[j].Name == name {
				return &doc.Marketplaces[i].Resources[j]
			}
		}
	}
	return nil
}

type v4UpdateResource struct {
	revision store.AssessedResourceRevision
	raw      []byte
	archive  string
	missing  atomic.Bool
}

type v4UpdateServer struct {
	*httptest.Server
	resources map[string]*v4UpdateResource
}

func (f *v4UpdateServer) setSkill(t *testing.T, name, body string) {
	t.Helper()
	canonical, err := hccartifact.FromIR(ir.NewSkill(name, name+" description", body, nil, nil, ir.SourceRef{}))
	if err != nil {
		t.Fatal(err)
	}
	canonical.Manifest.RegistryID = "src"
	canonical.Manifest.RegistrySlug = "tools"
	raw, archiveDigest, err := hccartifact.Encode(canonical)
	if err != nil {
		t.Fatal(err)
	}
	resource := f.resources[name]
	if resource == nil {
		resource = &v4UpdateResource{}
		f.resources[name] = resource
	}
	resource.raw = raw
	resource.archive = archiveDigest
	resource.revision = testAssessedMarketplaceRevision(t, store.ResourceRevision{
		Coordinate:    store.ResourceCoordinate{Marketplace: "mp", Registry: "src", Kind: "skill", Name: name},
		ContentDigest: store.RevisionDigest(canonical.Manifest.ContentDigest),
		ArchiveDigest: store.ArchiveDigest(archiveDigest),
	})
}

func newV4UpdateServer(t *testing.T, names ...string) *v4UpdateServer {
	t.Helper()
	fake := &v4UpdateServer{resources: map[string]*v4UpdateResource{}}
	fake.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/.well-known/agent-marketplace.json":
			_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("mp", "http://"+r.Host))
		case strings.HasPrefix(r.URL.Path, "/api/v1/registries/"):
			_ = json.NewEncoder(w).Encode(mpapi.RegistryDTO{ID: "src", Slug: "tools", Origins: []string{"https://example.com/tools.git"}, Ref: "main", Roots: []store.RegistryRoot{{Path: ".agents"}}, Acquisition: store.AcquisitionMirror, Listed: true})
		case strings.HasPrefix(r.URL.Path, "/api/v1/resources/"):
			segments := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/resources/"), "/")
			if len(segments) < 3 || (segments[0] != "tools" && segments[0] != "src") {
				http.NotFound(w, r)
				return
			}
			resource, ok := fake.resources[segments[2]]
			latest := len(segments) == 3
			exact := len(segments) == 5 && segments[3] == "revisions" && ok && segments[4] == string(resource.revision.ContentDigest)
			if (latest && (!ok || resource.missing.Load())) || (!latest && !exact) {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(resource.revision)
		case strings.HasPrefix(r.URL.Path, "/api/v1/artifacts/sha256/"):
			for _, resource := range fake.resources {
				if strings.TrimPrefix(resource.archive, "sha256:") == strings.TrimPrefix(r.URL.Path, "/api/v1/artifacts/sha256/") {
					w.Header().Set("Content-Type", "application/vnd.agent-marketplace.artifact.v1.tar+gzip")
					_, _ = w.Write(resource.raw)
					return
				}
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fake.Close)
	for _, name := range names {
		fake.setSkill(t, name, name+" body v1")
	}
	return fake
}

func createAndPushTag(t *testing.T, repoDir, tag string) {
	t.Helper()

	runGit(t, repoDir, "tag", tag)
	runGit(t, repoDir, "push", "origin", tag)
}
