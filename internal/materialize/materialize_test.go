package materialize

import (
	"context"
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hasDiagCode returns true if diags contains a diagnostic with the given code.
func hasDiagCode(diags []diag.Diagnostic, code string) bool {
	for _, d := range diags {
		if d.Code == code {
			return true
		}
	}
	return false
}

// TestRunHookArtifactsAreNotPrunedOnSecondSync is a regression test for
// Hook merge artifacts must not be deleted by syncArtifactLinks on
// every sync. The hooks directory contains only merge (fragment) artifacts;
// the previous behaviour called syncArtifactLinks(hooks_dir, [], prune=true)
// which deleted all files before materializeMergeArtifacts re-wrote them.
// spec: hook-resources/repeat-sync-is-byte-identical
func TestRunHookArtifactsAreNotPrunedOnSecondSync(t *testing.T) {
	repoRoot := t.TempDir()
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	hook := ir.NewHook("pre-tool-use", "PreToolUse", "echo check", "command", nil, ir.SourceRef{})
	resolved := []resolver.ResolvedArtifact{ingestedHookFixture(t, config.RepoCommitted, hcc.TargetFactory, "pre-tool-use", hook, nil)}

	report1, err := Run(context.Background(), repoRoot, resolved)
	if err != nil {
		t.Fatalf("first run: expected no error, got %v", err)
	}
	if report1.TotalWritten() == 0 {
		t.Fatal("first run: expected hook artifacts to be written")
	}

	hooksFile := filepath.Join(repoRoot, ".factory", "hooks.json")
	if _, err := os.Stat(hooksFile); err != nil {
		t.Fatalf("first run: expected hooks.json to exist at %s: %v", hooksFile, err)
	}
	content1, err := os.ReadFile(hooksFile)
	if err != nil {
		t.Fatalf("first run: read hooks.json: %v", err)
	}

	report2, err := Run(context.Background(), repoRoot, resolved)
	if err != nil {
		t.Fatalf("second run: expected no error, got %v", err)
	}

	if report2.TotalRemoved() != 0 {
		t.Fatalf("second run: expected 0 removed (hooks must not be pruned), got %d: %v",
			report2.TotalRemoved(), report2.PerTarget[hcc.TargetFactory].Removed)
	}

	content2, err := os.ReadFile(hooksFile)
	if err != nil {
		t.Fatalf("second run: read hooks.json: %v", err)
	}
	if string(content1) != string(content2) {
		t.Fatalf("second run: hooks.json content changed between syncs:\nbefore: %s\nafter:  %s", content1, content2)
	}
}

// TestRunExcludedHookEntryRemovedFromMergedFile verifies that when a hook is
// excluded (no longer in the resolved list), its managed entry is removed
// from the merged hooks.json — not just the support file symlink.
// spec: hook-resources/deselected-hook-is-removed-from-the-merged-file
func TestRunExcludedHookEntryRemovedFromMergedFile(t *testing.T) {
	repoRoot := t.TempDir()
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	// Create source dirs with hook definitions and scripts.
	definition1 := []byte(`{"PostToolUse":[{"matcher":"Write|Edit","hooks":[{"type":"command","command":"${CLAUDE_PLUGIN_ROOT}/hooks/remind.sh"}]}]}`)
	resolved1, sourceDir1 := sourceBackedHookFixtures(t, "claude", config.RepoCommitted, hcc.TargetFactory, "post-tool-use-remind", definition1, map[string][]byte{"hooks/remind.sh": []byte("#!/bin/bash\necho remind\n")})
	if err := os.Chmod(filepath.Join(sourceDir1, "hooks", "remind.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	definition2 := []byte(`{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"${CLAUDE_PLUGIN_ROOT}/hooks/check.sh"}]}]}`)
	resolved2, sourceDir2 := sourceBackedHookFixtures(t, "claude", config.RepoCommitted, hcc.TargetFactory, "pre-tool-use-check", definition2, map[string][]byte{"hooks/check.sh": []byte("#!/bin/bash\necho check\n")})
	if err := os.Chmod(filepath.Join(sourceDir2, "hooks", "check.sh"), 0o755); err != nil {
		t.Fatal(err)
	}

	// First sync: both hooks active.
	resolvedBoth := append(resolved1, resolved2...)
	if _, err := Run(context.Background(), repoRoot, resolvedBoth); err != nil {
		t.Fatalf("first run: %v", err)
	}

	hooksFile := filepath.Join(repoRoot, ".factory", "hooks.json")
	content1, _ := os.ReadFile(hooksFile)

	// Verify both events are present.
	var data map[string]any
	if err := json.Unmarshal(content1, &data); err != nil {
		t.Fatalf("parse hooks.json after first sync: %v", err)
	}
	if _, ok := data["PostToolUse"]; !ok {
		t.Fatalf("PostToolUse missing after first sync: %s", content1)
	}
	if _, ok := data["PreToolUse"]; !ok {
		t.Fatalf("PreToolUse missing after first sync: %s", content1)
	}

	// Second sync: exclude hook1 (PostToolUse). Only hook2 remains.
	resolvedOnly2 := resolved2
	if _, err := Run(context.Background(), repoRoot, resolvedOnly2); err != nil {
		t.Fatalf("second run: %v", err)
	}

	content2, _ := os.ReadFile(hooksFile)

	// PostToolUse should be gone (the only hook for that event was excluded).
	var data2 map[string]any
	if err := json.Unmarshal(content2, &data2); err != nil {
		t.Fatalf("parse hooks.json after second sync: %v", err)
	}
	if _, ok := data2["PostToolUse"]; ok {
		t.Errorf("PostToolUse should have been removed from hooks.json after excluding the only hook for that event: %s", content2)
	}
	// PreToolUse should still be present.
	if _, ok := data2["PreToolUse"]; !ok {
		t.Errorf("PreToolUse should still be present: %s", content2)
	}

	// The remind.sh support artifact should have been pruned while the
	// namespaced check.sh artifact survives.
	supportLeaves := map[string]bool{}
	if err := filepath.WalkDir(filepath.Join(repoRoot, ".factory", "hook-support"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			supportLeaves[filepath.Base(p)] = true
		}
		return nil
	}); err != nil {
		t.Fatalf("walk hook-support: %v", err)
	}
	if supportLeaves["remind.sh"] {
		t.Errorf("remind.sh support artifact should have been pruned")
	}
	if !supportLeaves["check.sh"] {
		t.Errorf("check.sh support artifact should still exist")
	}
}

// spec: materialization/repository-scope-hook-command-stays-repository-relative
func TestRunFactoryHookCommandPointsIntoInstallRoot(t *testing.T) {
	repoRoot := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	provider := nativeSupportSource(t, "claude", "hooks/hooks.json", nativeSupportClaudeFiles("${CLAUDE_PLUGIN_ROOT}/scripts/check.sh"))
	provider.Source = config.RepoCommitted
	provider.Harnesses = []hcc.Target{hcc.TargetFactory}
	resolved := nativeSupportResolve(t, hcc.TargetFactory, false, []resolver.ResolvedArtifact{provider})

	report, err := Run(context.Background(), repoRoot, resolved)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if hasErrorDiagnostics(report.Diags) {
		t.Fatalf("unexpected error diagnostics: %v", report.Diags)
	}

	loc := nativeSupportLocationFor(t, hcc.TargetFactory)
	hookFile := filepath.Join(repoRoot, filepath.FromSlash(loc.repoFile))
	commands := nativeSupportCommands(t, loc, hookFile, 1)
	installed, ref := loc.installedRef(t, commands[0], repoRoot, "", false)
	wantCommand := loc.repoBase + filepath.ToSlash(ref)
	if commands[0] != wantCommand || !strings.HasPrefix(commands[0], `"$FACTORY_PROJECT_DIR"/.factory/hook-support/`) {
		t.Fatalf("materialized command = %q, want repository-relative support path %q", commands[0], wantCommand)
	}
	if data, err := os.ReadFile(installed); err != nil || string(data) != nativeSupportScriptBody {
		t.Fatalf("installed support file = %q (%v)", data, err)
	}
}
