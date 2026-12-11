package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/lifecycle"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func dependencyReadOnlyEntrypoints() map[string]func() error {
	entries := map[string]func() error{
		"direct-list":   func() error { return runList(context.Background(), io.Discard, io.Discard, "") },
		"direct-status": func() error { return runStatus(context.Background(), io.Discard, time.Now(), statusOutputOptions{}) },
		"direct-check":  func() error { return runSyncCheck(context.Background(), io.Discard, false) },
	}
	for _, args := range [][]string{{"sync", "--locked"}, {"sync", "--offline"}, {"sync", "--locked", "--offline"}, {"sync", "--check"}, {"lock", "--check"}, {"list"}, {"status"}, {"update", "--dry-run"}, {"update", "--dry-run", "--include-diff"}} {
		entries[strings.Join(args, " ")] = func() error { _, err := executeCommand(args...); return err }
	}
	for name, mode := range map[string]lifecycle.LockMode{"locked": {Locked: true}, "offline": {Offline: true}, "check": {Check: true}} {
		entries["direct-"+name+"-locks"] = func() error {
			root := config.FindRepoRoot()
			_, _, _, err := lifecycle.PrepareRuntimeLocks(context.Background(), root, root, mode)
			return err
		}
	}
	return entries
}

func dependencyTreeSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	result := make(map[string]string)
	if err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		var data []byte
		if info.Mode().IsRegular() {
			data, err = os.ReadFile(path)
			if err != nil {
				return err
			}
		}
		result[path] = fmt.Sprintf("%v %v %s", info.Mode(), info.ModTime(), data)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return result
}

func setupDependencyInspection(t *testing.T) (string, string, string) {
	t.Helper()
	root := canonicalTempDir(t)
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	writeFile(t, filepath.Join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [factory]\n")
	repo := filepath.Join(root, "repo")
	writeFile(t, filepath.Join(repo, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [factory]\n")
	withWorkingDir(t, repo)
	config.ResetRepoRootCache()
	t.Cleanup(config.ResetRepoRootCache)
	state, err := lifecycle.DependencyStateDir()
	if err != nil {
		t.Fatal(err)
	}
	return root, repo, state
}

// spec: consumer-config-format/read-only-commands-preserve-pending-transactions
func TestReadOnlyDependencyEntrypointsPreservePendingTransactions(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	entrypoints := dependencyReadOnlyEntrypoints()
	entrypoints["direct-list-from"] = func() error {
		return runListFrom(context.Background(), io.Discard, io.Discard, ".", "", "", "")
	}
	entrypoints["list --from"] = func() error {
		_, err := executeCommand("list", "--from", ".")
		return err
	}
	for name, run := range entrypoints {
		for _, stage := range []dependencytxn.FaultStage{dependencytxn.FaultAfterJournal, dependencytxn.FaultAfterPublish} {
			t.Run(name+"/"+string(stage), func(t *testing.T) {
				root, repo, state := setupDependencyInspection(t)
				configPath := filepath.Join(repo, ".agents", "config.yaml")
				generation, err := dependencytxn.ReadGeneration(configPath)
				if err != nil {
					t.Fatal(err)
				}
				injected := errors.New("interrupted transaction")
				_, err = dependencytxn.Commit(context.Background(), state, []dependencytxn.DesiredFile{
					{Path: configPath, Expected: generation, Bytes: []byte("apiVersion: agent-marketplace/v2\nharnesses: [factory]\nregistries: []\n"), Mode: 0o600},
					{Path: filepath.Join(repo, ".agents", "lock.yaml"), Bytes: []byte("apiVersion: agent-marketplace-lock/v1\nscope: repo\nregistries: []\n"), Mode: 0o640},
				}, dependencytxn.WithFaultHook(func(point dependencytxn.FaultPoint) error {
					if point.Stage == stage && (stage != dependencytxn.FaultAfterPublish || point.Index == 0) {
						return injected
					}
					return nil
				}))
				if !errors.Is(err, injected) {
					t.Fatalf("seed pending transaction: %v", err)
				}
				if err := os.Chmod(state, 0o750); err != nil {
					t.Fatal(err)
				}
				before := dependencyTreeSnapshot(t, root)
				err = run()
				if !errors.Is(err, dependencytxn.ErrRecoveryRequired) {
					t.Errorf("error = %v, want dependency.recovery-required", err)
				}
				if after := dependencyTreeSnapshot(t, root); !reflect.DeepEqual(before, after) {
					t.Errorf("read-only entrypoint changed bytes, modes, timestamps, or recovery evidence\nbefore: %v\nafter: %v", before, after)
				}
			})
		}
	}
}
