package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func mustWriteFile(t *testing.T, path string, contents []byte) {
	t.Helper()
	if err := os.WriteFile(path, contents, 0o644); err != nil {
		t.Fatalf("expected write file %q to succeed: %v", path, err)
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("expected git %v to succeed: %v (%s)", args, err, output)
	}
}

func writeAgentsConfig(t *testing.T, dir string) {
	t.Helper()
	agentsDir := filepath.Join(dir, ".agents")
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "apiVersion: agent-marketplace/v4\nharnesses:\n  - factory\n"
	if err := os.WriteFile(filepath.Join(agentsDir, "config.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeTrustedOrganizationLock(t *testing.T, configPath string) {
	t.Helper()
	lockPath := OrganizationLockPath(configPath)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("mkdir parent: %v", err)
	}
	if err := os.WriteFile(lockPath, []byte("apiVersion: agent-marketplace-lock/v1\nscope: organization\n"), 0o644); err != nil {
		t.Fatalf("write lock: %v", err)
	}
}
