package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// boundaryLayer builds a repository layer fixture and returns the repo root
// and its .agents directory.
func boundaryLayer(t *testing.T) (string, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "repo")
	agents := filepath.Join(repo, ".agents")
	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	return repo, agents
}

// boundaryUserLayer builds the user layer fixture inside a sandboxed HOME.
func boundaryUserLayer(t *testing.T) (string, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(filepath.Join(home, ".agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	return home, filepath.Join(home, ".agents")
}

func assertNoConfigTempResidue(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Fatalf("config temp residue in %s: %s", dir, entry.Name())
		}
	}
}

// spec: config-mutation/approved-layer-links-receive-real-updates
func TestWriteConfigDocumentPreservesContainedRepositoryLink(t *testing.T) {
	_, agents := boundaryLayer(t)
	target := filepath.Join(agents, "shared", "base.yaml")
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("apiVersion: agent-marketplace/v4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(agents, "config.yaml")
	if err := os.Symlink(filepath.Join("shared", "base.yaml"), link); err != nil {
		t.Fatal(err)
	}

	if _, _, err := readOrInitConfig(link); err != nil {
		t.Fatalf("readOrInitConfig through contained link: %v", err)
	}
	if err := SetHarnessesInConfig(link, []string{"factory"}); err != nil {
		t.Fatalf("SetHarnessesInConfig through contained link: %v", err)
	}

	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link was replaced: %v, %v", info, err)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "factory") {
		t.Fatalf("target content = %q", data)
	}
	assertNoConfigTempResidue(t, agents)
	assertNoConfigTempResidue(t, filepath.Dir(target))
}
