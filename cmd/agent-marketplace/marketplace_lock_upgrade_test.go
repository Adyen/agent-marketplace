package main

import (
	"errors"
	"github.com/Adyen/agent-marketplace/internal/lifecycle"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"os"
	"path/filepath"
	"testing"
)

// spec: deployed-acquisition-locks/check-reports-changes-to-missing-locks
func TestV1LockCheckReportsVersionUpgradeRequiredWithoutWriting(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))

	origin, working := createBareRepoWithWorkingClone(t, "v1-check.git")
	writeSkill(t, working, "review", "Review", nil)
	commitAndPushAll(t, working, "seed")

	repo := t.TempDir()
	configPath := filepath.Join(repo, ".agents", "config.yaml")
	lockPath := filepath.Join(repo, ".agents", "lock.yaml")
	writeConfig(t, configPath, "apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources:\n  tools:\n    git: file://"+origin+"\n    ref: main\nresources:\n  tools: {all: true}\n")
	withWorkingDir(t, repo)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}
	doc := readLockDocument(t, lockPath)
	if doc.APIVersion != lockfile.APIVersionV2 || len(doc.Registries) != 1 {
		t.Fatalf("initial lock = %#v, want Git-only v2", doc)
	}

	doc.APIVersion = lockfile.APIVersionV1
	v1Bytes, err := lockfile.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lockPath, v1Bytes, 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := executeCommand("lock", "--check", "--scope", "repo")
	var lifecycle *lifecycle.LockLifecycleError
	if !errors.As(err, &lifecycle) || lifecycle.Code != "lock.version-upgrade-required" || lifecycle.Scope != lockfile.ScopeRepo || lifecycle.Path != lockPath {
		t.Fatalf("lock --check on writable v1 = %v, want scoped lock.version-upgrade-required at %s\n%s", err, lockPath, output)
	}
	after, err := os.ReadFile(lockPath)
	if err != nil || string(after) != string(v1Bytes) {
		t.Fatalf("lock --check rewrote the v1 lock: %v\n%s", err, after)
	}
	if output, err := executeCommand("sync", "--locked"); err != nil {
		t.Fatalf("locked consumption rejected a matching v1 lock: %v\n%s", err, output)
	}
	userLockPath := filepath.Join(home, ".agents", "lock.yaml")
	writeConfig(t, filepath.Join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nsources:\n  personal:\n    git: file://"+origin+"\n    ref: main\n")
	output, err = executeCommand("lock", "--check")
	if !errors.As(err, &lifecycle) || lifecycle.Code != "lock.change-required" {
		t.Fatalf("lock --check with v1 and missing user lock = %v, want lock.change-required\n%s", err, output)
	}
	if _, err := os.Lstat(userLockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lock --check created user lock: %v", err)
	}
	writeConfig(t, configPath, "apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources:\n  tools:\n    git: file://"+origin+"\n    ref: changed\nresources:\n  tools: {all: true}\n")
	output, err = executeCommand("lock", "--check", "--scope", "repo")
	if !errors.As(err, &lifecycle) || lifecycle.Code != "lock.change-required" {
		t.Fatalf("lock --check with v1 and real drift = %v, want lock.change-required\n%s", err, output)
	}
	after, err = os.ReadFile(lockPath)
	if err != nil || string(after) != string(v1Bytes) {
		t.Fatalf("lock --check with drift rewrote the v1 lock: %v\n%s", err, after)
	}
}
