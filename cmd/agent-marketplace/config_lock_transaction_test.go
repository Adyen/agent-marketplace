package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRepositoryIgnoresDependencyTransactionLockFiles(t *testing.T) {
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Clean(filepath.Join(root, "..", ".."))
	cmd := exec.Command("git", "-C", root, "check-ignore", "--no-index", "-q", ".agents/config.yaml.dependencytxn.lock")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("dependency transaction lock is not ignored: %v\n%s", err, output)
	}
}
