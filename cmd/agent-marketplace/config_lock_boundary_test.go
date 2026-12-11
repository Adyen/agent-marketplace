package main

import (
	"os"
	"path/filepath"
	"testing"
)

// spec: config-mutation/purge-removes-an-approved-layer-link-without-deleting-its-target
func TestDeinitPurgeRemovesApprovedUserDotfileLink(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))

	target := filepath.Join(home, "dotfiles", "agents.yaml")
	writeFile(t, target, "apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources: {}\n")
	before, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	userConfig := filepath.Join(home, ".agents", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(userConfig), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, userConfig); err != nil {
		t.Fatal(err)
	}
	withWorkingDir(t, home)

	out, err := executeCommand("deinit", "--scope", "user", "--purge-config")
	if err != nil {
		t.Fatalf("purge through dotfile link: %v\n%s", err, out)
	}

	if _, lerr := os.Lstat(userConfig); !os.IsNotExist(lerr) {
		t.Fatalf("dotfile link survived purge: %v", lerr)
	}
	after, err := os.ReadFile(target)
	if err != nil || string(after) != string(before) {
		t.Fatalf("dotfile target mutated: %q, %v", after, err)
	}
	afterInfo, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if afterInfo.Mode() != beforeInfo.Mode() || !os.SameFile(beforeInfo, afterInfo) || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatalf("dotfile target metadata changed: mode %v→%v mtime %v→%v", beforeInfo.Mode(), afterInfo.Mode(), beforeInfo.ModTime(), afterInfo.ModTime())
	}
}
