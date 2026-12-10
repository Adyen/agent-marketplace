package main

import (
	"context"
	"github.com/Adyen/agent-marketplace/internal/session"
	"os"
	"path/filepath"
	"testing"
)

// spec: resource-selection/tui-update-proceeds-when-no-selection-newly-stops-resolving
func TestTUIUpdateProceedsWhenNoSelectionNewlyStopsResolving(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	for _, tc := range []struct {
		name      string
		seed      func(t *testing.T, working string)
		resources string
		mutate    func(t *testing.T, working string)
	}{
		{
			name: "selection-already-missing",
			seed: func(t *testing.T, working string) {
				writeSkill(t, working, "kept", "Kept v1", nil)
			},
			resources: "    include: [skill/kept, skill/ghost]\n",
			mutate: func(t *testing.T, working string) {
				writeSkill(t, working, "kept", "Kept v2", nil)
			},
		},
		{
			name: "all-resources-renamed",
			seed: func(t *testing.T, working string) {
				writeSkill(t, working, "alpha", "Alpha v1", nil)
				writeSkill(t, working, "beta", "Beta v1", nil)
			},
			resources: "    all: true\n",
			mutate: func(t *testing.T, working string) {
				if err := os.RemoveAll(filepath.Join(working, "skills", "beta")); err != nil {
					t.Fatal(err)
				}
				writeSkill(t, working, "beta-renamed", "Beta v2", nil)
			},
		},
		{
			name: "member-removed-from-definition",
			seed: func(t *testing.T, working string) {
				writeSkill(t, working, "alpha", "Alpha v1", nil)
				writeSkill(t, working, "beta", "Beta v1", nil)
				writeCollection(t, working, "bundle", `
apiVersion: agent-marketplace/v1
kind: Collection
name: bundle
version: 1.0.0
skills:
  - name: alpha
  - name: beta
`)
			},
			resources: "    include: [collection/bundle]\n",
			mutate: func(t *testing.T, working string) {
				if err := os.RemoveAll(filepath.Join(working, "skills", "beta")); err != nil {
					t.Fatal(err)
				}
				writeCollection(t, working, "bundle", `
apiVersion: agent-marketplace/v1
kind: Collection
name: bundle
version: 1.1.0
skills:
  - name: alpha
`)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, repoRoot, _ := updateRefusalWorkspace(t)
			origin, working := createBareRepoWithWorkingClone(t, "tui-proceeds-"+tc.name+".git")
			tc.seed(t, working)
			commitAndPushAll(t, working, "seed")

			writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nsources:\n  registry:\n    git: file://"+origin+"\n    ref: main\nresources:\n  registry:\n"+tc.resources)
			withWorkingDir(t, repoRoot)
			if output, err := executeCommand("sync"); err != nil {
				t.Fatalf("initial sync: %v\n%s", err, output)
			}
			lockPath := filepath.Join(repoRoot, ".agents", "lock.yaml")
			beforeCommit := readLockDocument(t, lockPath).Registries[0].Commit

			tc.mutate(t, working)
			commitAndPushAll(t, working, "mutate upstream")

			if _, err := session.RuntimeDependencyLifecycle(context.Background(), mustWorkspace(t, repoRoot), true); err != nil {
				t.Fatalf("TUI update refused: %v", err)
			}
			if got := readLockDocument(t, lockPath).Registries[0].Commit; got == beforeCommit {
				t.Fatal("TUI update did not advance the acquisition lock")
			}
		})
	}
}
