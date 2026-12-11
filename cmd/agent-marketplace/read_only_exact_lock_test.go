package main

import (
	"path/filepath"
	"testing"
)

func setupReadOnlyExactRegistry(t *testing.T) (repo, origin, working, lockPath string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	origin, working = createBareRepoWithWorkingClone(t, "read-only-exact.git")
	writeSkill(t, working, "locked-skill", "Locked", nil)
	commitAndPushAll(t, working, "locked")
	repo = filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repo, ".agents", "config.yaml"), `
sources:
  locked:
    git: file://`+origin+`
    ref: main
resources:
  locked:
    include: [skill/locked-skill]
`)
	withWorkingDir(t, repo)
	if output, err := executeCommand("lock", "--scope", "repo"); err != nil {
		t.Fatalf("create exact lock: %v\n%s", err, output)
	}
	return repo, origin, working, filepath.Join(repo, ".agents", "lock.yaml")
}
