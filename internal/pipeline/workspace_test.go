package pipeline

import (
	"context"
	"errors"
	"github.com/Adyen/agent-marketplace/internal/config"
	"os"
	"path/filepath"
	"testing"
)

// mustWorkspace builds a repository-root workspace for tests that do not
// exercise workspace validation itself.
func mustWorkspace(t testing.TB, repoRoot string) Workspace {
	t.Helper()
	ws, err := NewWorkspace(repoRoot, "")
	if err != nil {
		t.Fatalf("NewWorkspace(%q): %v", repoRoot, err)
	}
	return ws
}

// mustNestedWorkspace builds a nested-local workspace for tests that do not
// exercise workspace validation itself.
func mustNestedWorkspace(t testing.TB, repoRoot, localConfigDir string) Workspace {
	t.Helper()
	ws, err := NewWorkspace(repoRoot, localConfigDir)
	if err != nil {
		t.Fatalf("NewWorkspace(%q, %q): %v", repoRoot, localConfigDir, err)
	}
	return ws
}

// spec: workspace-resolution/escaping-personal-local-root
func TestNewWorkspaceRejectsMissingLeafBeneathEscapingSymlink(t *testing.T) {
	// Canonical roots keep the unresolved lexical candidate beneath the
	// repository root so only physical containment can reject it.
	repoRoot := canonicalTempDir(t)
	outside := canonicalTempDir(t)
	link := filepath.Join(repoRoot, "local")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatalf("symlink in-repo dir to outside dir: %v", err)
	}
	// The leaf does not exist yet: the candidate is lexically beneath the
	// repository root, but its deepest existing ancestor resolves outside it.
	candidate := filepath.Join(link, "missing")

	if _, err := NewWorkspace(repoRoot, candidate); !errors.Is(err, ErrInvalidWorkspace) {
		t.Fatalf("NewWorkspace missing leaf beneath escaping symlink error = %v; want ErrInvalidWorkspace", err)
	}
}

// spec: workspace-resolution/nested-personal-local-synchronization
func TestSyncNestedLocalLoadsRepoConfigAndMaterializesBelowIt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repoRoot := t.TempDir()
	subdir := filepath.Join(repoRoot, "subdir")

	registryRoot := filepath.Join(t.TempDir(), "registry")
	writeSkill(t, registryRoot, "nested-skill", "A nested-local skill", []string{"test"})

	writeFile(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `apiVersion: agent-marketplace/v4
harnesses:
  - factory
sources:
  nested: {directory: `+registryRoot+`}
resources:
  nested: [skill/nested-skill]
`)
	writeFile(t, filepath.Join(subdir, ".agents", "config.local.yaml"), `apiVersion: agent-marketplace/v4
sources: {}
resources: {}
`)

	globalPath := filepath.Join(t.TempDir(), "global.yaml")
	writeFile(t, globalPath, `apiVersion: agent-marketplace/v4
harnesses:
  - factory
sources: {}
resources: {}
`)

	ws := mustNestedWorkspace(t, repoRoot, subdir)
	result := Sync(context.Background(), ResolveOptions{
		Workspace: ws,
		NoBackup:  true,
		EffectiveOpts: config.LoadEffectiveOptions{
			OrganizationPath: filepath.Join(t.TempDir(), "missing-org.yaml"),
			GlobalPath:       globalPath,
		},
	})

	if len(result.Errors) != 0 {
		t.Fatalf("nested-local sync errors = %v", result.Errors)
	}
	if !hasResolvedSkill(result.Resolved, "nested-skill") {
		t.Fatalf("expected nested-skill resolved from the repository config, got %#v", result.Resolved)
	}
	if len(result.Resolved) != 1 || result.Resolved[0].Source != config.RepoCommitted || result.Resolved[0].RegistryURL != registryRoot {
		t.Fatalf("nested-local sync changed repository selection ownership: %#v", result.Resolved)
	}
	if _, err := os.Stat(filepath.Join(subdir, ".factory", "skills", "nested-skill")); err != nil {
		t.Fatalf("expected materialization below the nested local root: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(repoRoot, ".factory", "skills", "nested-skill")); !os.IsNotExist(err) {
		t.Fatalf("nested-local sync materialized at the repository root: %v", err)
	}
}
