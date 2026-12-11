package main

import (
	"context"
	"errors"
	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/lifecycle"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// spec: update-preview/pending-dependency-transaction-is-not-replayed
func TestUpdateDryRunRefusesPendingJournalWithoutReplay(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	_, working, repoRoot, configPath := previewTestSetup(t)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v2 newer upstream", []string{"openstack"})
	commitAndPushAll(t, working, "advance v2")

	stateDir, err := lifecycle.DependencyStateDir()
	if err != nil {
		t.Fatal(err)
	}
	configGeneration, err := dependencytxn.ReadGeneration(configPath)
	if err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(repoRoot, ".agents", "lock.yaml")
	lockGeneration, err := dependencytxn.ReadGeneration(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	injected := errors.New("interrupted transaction")
	_, err = dependencytxn.Commit(context.Background(), stateDir, []dependencytxn.DesiredFile{
		{Path: configPath, Expected: configGeneration, Bytes: []byte("apiVersion: agent-marketplace/v2\nharnesses: [factory]\nregistries: []\n"), Mode: 0o600},
		{Path: lockPath, Expected: lockGeneration, Bytes: []byte("apiVersion: agent-marketplace-lock/v1\nscope: repo\nregistries: []\n"), Mode: 0o640},
	}, dependencytxn.WithFaultHook(func(point dependencytxn.FaultPoint) error {
		if point.Stage == dependencytxn.FaultAfterJournal {
			return injected
		}
		return nil
	}))
	if !errors.Is(err, injected) {
		t.Fatalf("seed pending transaction: %v", err)
	}
	before := snapshotConsumerTree(t, repoRoot)

	for _, args := range [][]string{{}, {"--include-diff"}} {
		output, err := updateDryRun(t, args...)
		if !strings.Contains(err.Error(), "dependency.recovery-required") {
			t.Fatalf("dry-run %v does not refuse the pending journal: %v\n%s", args, err, output)
		}
	}
	assertTreesIdentical(t, "consumer", before, snapshotConsumerTree(t, repoRoot))
}

// spec: update-preview/unsupported-consumer-input-refuses-before-new-work
func TestUpdateDryRunUnsupportedRootRefusesBeforeNewWork(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	origin, working, repoRoot, _ := previewTestSetup(t)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v2 newer upstream", []string{"openstack"})
	commitAndPushAll(t, working, "advance v2")

	// Replace the required root with a versionless document and remove the
	// existing lock so refusal must happen before any new acquisition or lock
	// creation.
	configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	if err := os.Remove(filepath.Join(repoRoot, ".agents", "lock.yaml")); err != nil {
		t.Fatal(err)
	}
	// writeFile, not writeConfig: the helper adds the required apiVersion to
	// repo config.yaml, which would hide the versionless-root refusal.
	writeFile(t, configPath, "harnesses: [factory]\nsources:\n  infra:\n    git: file://"+origin+"\n    ref: main\nresources:\n  infra:\n    include: [skill/vm-lifecycle]\n")

	beforeCache := snapshotConsumerTree(t, cache.CacheDir())
	if len(beforeCache) == 0 {
		t.Fatal("refusal fixture has no acquired cache state to preserve")
	}

	for _, args := range [][]string{{}, {"--include-diff"}} {
		output, err := updateDryRun(t, args...)
		if err == nil {
			t.Fatalf("dry-run %v accepted a versionless required root:\n%s", args, output)
		}
		if !strings.Contains(output, "v4.api-version-required") {
			t.Fatalf("refusal does not name the required apiVersion refusal:\n%s\nerror: %v", output, err)
		}
	}
	if _, err := os.Stat(filepath.Join(repoRoot, ".agents", "lock.yaml")); !os.IsNotExist(err) {
		t.Fatalf("refused dry-run created the missing lock: %v", err)
	}
	assertTreesIdentical(t, "cache", beforeCache, snapshotConsumerTree(t, cache.CacheDir()))
}

// spec: update-preview/preview-preserves-an-existing-installation-in-either-materialization-mode
func TestUpdateDryRunPreservesInstallationInBothMaterializationModes(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	origin, working, repoRoot, configPath := previewTestSetup(t)
	// One child runs both modes; command-test isolation matches top-level
	// test names only, so the matrix stays in this single child.
	for _, mode := range []string{"symlink", "file"} {
		if mode == "file" {
			writeConfig(t, configPath, `
apiVersion: agent-marketplace/v4
materialization: {mode: file}
sources:
  infra:
    git: file://`+origin+`
    ref: main
resources:
  infra:
    include: [skill/vm-lifecycle]
`)
		}
		if output, err := executeCommand("sync"); err != nil {
			t.Fatalf("sync (%s mode): %v\n%s", mode, err, output)
		}
		stateHome := os.Getenv("XDG_STATE_HOME")
		if stateHome == "" {
			stateHome = filepath.Join(os.Getenv("HOME"), ".local", "state")
		}
		beforeState := snapshotConsumerTree(t, repoRoot)
		beforeOwnership := snapshotConsumerTree(t, filepath.Join(stateHome, "agent-marketplace"))

		writeSkill(t, working, "vm-lifecycle", "VM lifecycle v2 for "+mode, []string{"openstack"})
		writeSupportFile(t, working, "vm-lifecycle", "runbook.txt", "v2 runbook "+mode)
		commitAndPushAll(t, working, "advance v2 for "+mode)

		output, err := updateDryRun(t, "--include-diff")
		if err != nil {
			t.Fatalf("dry-run (%s mode) failed: %v\n%s", mode, err, output)
		}
		if !strings.Contains(output, "VM lifecycle v2 for "+mode) {
			t.Fatalf("dry-run (%s mode) did not show the proposed update:\n%s", mode, output)
		}
		assertTreesIdentical(t, "consumer ("+mode+" mode)", beforeState, snapshotConsumerTree(t, repoRoot))
		assertTreesIdentical(t, "ownership-state ("+mode+" mode)", beforeOwnership, snapshotConsumerTree(t, filepath.Join(stateHome, "agent-marketplace")))

		// Mutation control: the fixture detects a real mutation, so the
		// no-write assertions above are not vacuous.
		if output, err := executeCommand("update"); err != nil {
			t.Fatalf("plain update (%s mode) failed: %v\n%s", mode, err, output)
		}
		installed := filepath.Join(repoRoot, ".factory", "skills", "vm-lifecycle", "SKILL.md")
		if body := readRequiredFile(t, installed); !strings.Contains(string(body), "VM lifecycle v2 for "+mode) {
			t.Fatalf("plain update (%s mode) did not change the installed body; preservation assertions are vacuous:\n%s", mode, body)
		}
	}
}

// spec: update-preview/preview-preserves-targeting-and-ref-bump-behavior
func TestUpdateDryRunBumpMatchesApplyingApplicability(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	origin, working, repoRoot, configPath := previewTestSetup(t)
	createAndPushTag(t, working, "v1.0.0")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v2", []string{"openstack"})
	writeSupportFile(t, working, "vm-lifecycle", "runbook.txt", "v2 runbook")
	commitAndPushAll(t, working, "advance v2")
	createAndPushTag(t, working, "v1.0.1")
	writeConfig(t, configPath, `
apiVersion: agent-marketplace/v4
sources:
  infra:
    git: file://`+origin+`
    ref: v1.0.0
resources:
  infra:
    include: [skill/vm-lifecycle]
`)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}
	beforeConfig := readRequiredFile(t, configPath)
	beforeLock := readRequiredFile(t, filepath.Join(repoRoot, ".agents", "lock.yaml"))
	beforeState := snapshotConsumerTree(t, repoRoot)

	output, err := updateDryRun(t, "--bump")
	if err != nil {
		t.Fatalf("dry-run --bump failed: %v\n%s", err, output)
	}
	for _, want := range []string{"refs to bump: 1", "v1.0.1", "Dry run: no updates were applied."} {
		if !strings.Contains(output, want) {
			t.Fatalf("dry-run --bump missing %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, "initial acquisition") {
		t.Errorf("ref bump was reported as initial acquisition:\n%s", output)
	}
	if !strings.Contains(output, `(ref "v1.0.0")`) || !strings.Contains(output, `(ref "v1.0.1")`) {
		t.Errorf("ref bump omitted the old or candidate ref:\n%s", output)
	}
	if string(readRequiredFile(t, configPath)) != string(beforeConfig) {
		t.Fatalf("dry-run --bump changed config bytes")
	}
	if string(readRequiredFile(t, filepath.Join(repoRoot, ".agents", "lock.yaml"))) != string(beforeLock) {
		t.Fatalf("dry-run --bump changed lock bytes")
	}
	assertTreesIdentical(t, "consumer", beforeState, snapshotConsumerTree(t, repoRoot))

	// Control: applying the same flags performs exactly the proposed edit.
	applyOutput, err := executeCommand("update", "--bump")
	if err != nil {
		t.Fatalf("applying update --bump failed: %v\n%s", err, applyOutput)
	}
	afterConfig := readRequiredFile(t, configPath)
	if !strings.Contains(string(afterConfig), "ref: v1.0.1") {
		t.Fatalf("applying bump did not rewrite the ref the preview proposed:\n%s", afterConfig)
	}
}
