package main

import (
	"github.com/Adyen/agent-marketplace/internal/cache"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestStatusCommandPrintsSyncedSkillsOrphansAndCollisions(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	infraOrigin, infraWorking := createBareRepoWithWorkingClone(t, "status-infra.git")
	writeSkill(t, infraWorking, "vm-lifecycle", "VM lifecycle", []string{"ops"})
	writeSkill(t, infraWorking, "shared-skill", "Shared", []string{"shared"})
	commitAndPushAll(t, infraWorking, "infra resources")
	securityOrigin, securityWorking := createBareRepoWithWorkingClone(t, "status-security.git")
	writeSkill(t, securityWorking, "shared-skill", "Shared", []string{"shared"})
	commitAndPushAll(t, securityWorking, "security resources")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  infra: {git: file://`+infraOrigin+`, ref: main}
  security: {git: file://`+securityOrigin+`, ref: main}
resources:
  infra: [skill/vm-lifecycle, skill/shared-skill]
  security: [skill/shared-skill]
`)

	// Create an orphaned skill as a managed SYMLINK (pointing to the cache so
	// it is recognized as agent-marketplace-managed). User-owned symlinks
	// (pointing outside the cache) are preserved per the coexistence principle.
	cacheDir := cache.CacheDir()
	if err := os.MkdirAll(filepath.Join(cacheDir, "compiled"), 0o755); err != nil {
		t.Fatalf("mkdir cache compiled dir: %v", err)
	}
	orphanedTarget := filepath.Join(cacheDir, "compiled", "orphaned-skill")
	if err := os.WriteFile(orphanedTarget, []byte("# orphaned"), 0o644); err != nil {
		t.Fatalf("write orphaned target: %v", err)
	}
	skillsDir := filepath.Join(repoRoot, ".factory", "skills")
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		t.Fatalf("mkdir skills dir: %v", err)
	}
	if err := os.Symlink(orphanedTarget, filepath.Join(skillsDir, "orphaned-skill")); err != nil {
		t.Fatalf("symlink orphaned skill: %v", err)
	}

	withWorkingDir(t, repoRoot)
	requireExactLocks(t)

	output, err := executeCommand("status")
	if err != nil {
		t.Fatalf("expected status command to succeed: %v\n%s", err, output)
	}

	for _, needle := range []string{
		"SYNCED RESOURCES",
		"NAME",
		"HARNESS",
		"factory",
		"TARGET",
		"REGISTRY",
		"REF",
		"CACHE",
		"vm-lifecycle",
		infraOrigin,
		"main",
		"locked: sha1:",
		"ORPHANED FILES",
		"orphaned-skill",
		filepath.Join(repoRoot, ".factory", "skills", "orphaned-skill"),
		"NAME COLLISIONS",
		"shared-skill",
		"using",
		strings.TrimSuffix(infraOrigin, ".git"),
		strings.TrimSuffix(securityOrigin, ".git"),
	} {
		if !strings.Contains(output, needle) {
			t.Fatalf("expected status output to contain %q, got:\n%s", needle, output)
		}
	}
}

// spec: status-reporting/nested-output-already-reconciled
// spec: status-reporting/nested-output-drifts
func TestStatusDriftNestedLocalConfig(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "status-nested.git")
	writeSkill(t, working, "nested-skill", "Nested skill", []string{"ops"})
	commitAndPushAll(t, working, "nested resource")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  hosted: {git: file://`+origin+`, ref: main}
resources:
  hosted: [skill/nested-skill]
`)
	nestedDir := filepath.Join(repoRoot, "nested")
	writeFile(t, filepath.Join(nestedDir, ".agents", "config.local.yaml"), "apiVersion: agent-marketplace/v4\n")

	cacheDir := cache.CacheDir()
	if err := os.MkdirAll(filepath.Join(cacheDir, "compiled"), 0o755); err != nil {
		t.Fatalf("mkdir cache compiled dir: %v", err)
	}
	parentTarget := filepath.Join(cacheDir, "compiled", "parent-skill")
	if err := os.WriteFile(parentTarget, []byte("# parent"), 0o644); err != nil {
		t.Fatalf("write parent target: %v", err)
	}
	parentArtifact := filepath.Join(repoRoot, ".factory", "skills", "parent-skill")
	if err := os.MkdirAll(filepath.Dir(parentArtifact), 0o755); err != nil {
		t.Fatalf("mkdir root skills dir: %v", err)
	}
	if err := os.Symlink(parentTarget, parentArtifact); err != nil {
		t.Fatalf("symlink parent artifact: %v", err)
	}

	withWorkingDir(t, nestedDir)

	output, err := executeCommand("sync")
	if err != nil {
		t.Fatalf("seed nested synchronized output: %v\n%s", err, output)
	}
	nestedArtifact := filepath.Join(nestedDir, ".factory", "skills", "nested-skill")
	if _, err := os.Lstat(nestedArtifact); err != nil {
		t.Fatalf("expected nested output at %s: %v", nestedArtifact, err)
	}
	if output, err = executeCommand("sync", "--check"); err != nil {
		t.Fatalf("expected sync --check to report no drift: %v\n%s", err, output)
	}

	output, err = executeCommand("status")
	if err != nil {
		t.Fatalf("expected status command to succeed: %v\n%s", err, output)
	}
	if !strings.Contains(output, "In sync") {
		t.Fatalf("expected DRIFT section to show 'In sync' after nested sync, got:\n%s", output)
	}
	if strings.Contains(output, "parent-skill") {
		t.Fatalf("expected status not to report parent-root artifacts, got:\n%s", output)
	}
	if _, err := os.Lstat(parentArtifact); err != nil {
		t.Fatalf("status must not modify parent artifact: %v", err)
	}

	if err := os.RemoveAll(nestedArtifact); err != nil {
		t.Fatalf("remove nested output to create drift: %v", err)
	}
	if output, err = executeCommand("sync", "--check"); err == nil {
		t.Fatalf("expected sync --check to report drift for missing nested output, got:\n%s", output)
	}
	output, err = executeCommand("status")
	if err != nil {
		t.Fatalf("expected status command to succeed: %v\n%s", err, output)
	}
	if strings.Contains(output, "In sync") {
		t.Fatalf("expected DRIFT section NOT to show 'In sync' with missing nested output, got:\n%s", output)
	}
	if !strings.Contains(output, "file(s) to write") {
		t.Fatalf("expected DRIFT section to mention files to write, got:\n%s", output)
	}
	if strings.Contains(output, "parent-skill") {
		t.Fatalf("expected status not to report parent-root removals, got:\n%s", output)
	}
	if _, statErr := os.Lstat(nestedArtifact); !os.IsNotExist(statErr) {
		t.Fatalf("status must not recreate the missing nested output, stat err: %v", statErr)
	}
}

// spec: status-reporting/root-inspection-and-exact-locks-remain-safe
func TestStatusDriftRootLevelAndExactLockFailureReadOnly(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "status-root-lock.git")
	writeSkill(t, working, "root-skill", "Root skill", []string{"ops"})
	commitAndPushAll(t, working, "root resource")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  hosted: {git: file://`+origin+`, ref: main}
resources:
  hosted: [skill/root-skill]
`)
	withWorkingDir(t, repoRoot)

	output, err := executeCommand("sync")
	if err != nil {
		t.Fatalf("seed root synchronized output: %v\n%s", err, output)
	}
	if err := os.RemoveAll(filepath.Join(repoRoot, ".factory", "skills", "root-skill")); err != nil {
		t.Fatalf("remove root output to create drift: %v", err)
	}
	output, err = executeCommand("status")
	if err != nil {
		t.Fatalf("expected status command to succeed: %v\n%s", err, output)
	}
	if strings.Contains(output, "In sync") || !strings.Contains(output, "file(s) to write") {
		t.Fatalf("expected root-level drift to report files to write, got:\n%s", output)
	}

	requireExactLocks(t)
	lockPath := filepath.Join(repoRoot, ".agents", "lock.yaml")
	corrupted := []byte("apiVersion: [broken\n")
	if err := os.WriteFile(lockPath, corrupted, 0o644); err != nil {
		t.Fatalf("corrupt exact lock: %v", err)
	}
	output, err = executeCommand("status")
	combined := output
	if err != nil {
		combined += "\n" + err.Error()
	}
	if !strings.Contains(combined, "lock.invalid") {
		t.Fatalf("expected status to report the exact-lock failure, err=%v\n%s", err, output)
	}
	data, readErr := os.ReadFile(lockPath)
	if readErr != nil || !reflect.DeepEqual(data, corrupted) {
		t.Fatalf("status must not modify the exact lock: %v", readErr)
	}
}
