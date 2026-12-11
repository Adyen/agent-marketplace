package materialize

import (
	"context"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"os"
	"path/filepath"
	"testing"
)

// spec: hook-resources/remaining-contributors-and-owned-removal-stay-supported
func TestCheckHookRemovalMissingSupportReferenceDoesNotBlock(t *testing.T) {
	isolateIndependentHookRun(t)
	repo := t.TempDir()
	fixture := writeProjectionSource(t, `${CLAUDE_PLUGIN_ROOT}/hooks/guard.sh`)
	if err := os.WriteFile(filepath.Join(fixture.root, "hooks", "keep.sh"), []byte("echo keep\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fixture.resolved.Harnesses = []hcc.Target{hcc.TargetFactory}
	before := []resolver.ResolvedArtifact{fixture.resolved}
	if report, err := Run(context.Background(), repo, before); err != nil || diag.HasErrors(report.Diags) {
		t.Fatalf("install: %v / %+v", err, report)
	}
	if err := os.Remove(fixture.support); err != nil {
		t.Fatal(err)
	}
	if diagnostics := CheckHookRemoval(repo, before, nil); len(diagnostics) != 0 {
		t.Fatalf("removal of a hook whose support reference went missing was blocked: %+v", diagnostics)
	}
}

// spec: hook-resources/file-based-hook-targets-keep-ordinary-removal-behavior
func TestCheckHookRemovalFileBasedTarget(t *testing.T) {
	repo := openCodeSandbox(t)
	t.Setenv("CODEX_HOME", filepath.Join(os.Getenv("HOME"), ".codex"))
	fixture := writeProjectionSource(t, "echo file-based-hook")
	fixture.resolved.Harnesses = []hcc.Target{hcc.TargetOpenCode}
	before := []resolver.ResolvedArtifact{fixture.resolved}
	report, err := Run(context.Background(), repo, before)
	if err != nil || diag.HasErrors(report.Diags) {
		t.Fatalf("install: %v / %+v", err, report)
	}
	declaration := filepath.Join(repo, ".opencode", "hooks", "agent-marketplace", "PreToolUse-command.json")
	adapter := filepath.Join(repo, ".opencode", "plugins", "agent-marketplace.js")
	declarationBytes, declarationMode, declarationMtime := fileSnapshot(t, declaration)
	adapterBytes, adapterMode, adapterMtime := fileSnapshot(t, adapter)

	if HasActiveNativeHooks(repo) {
		t.Error("file-based hooks must not activate the native aggregate preflight")
	}
	if diagnostics := CheckHookRemoval(repo, before, nil); len(diagnostics) != 0 {
		t.Errorf("aggregate preflight refused file-based hook removal: %+v", diagnostics)
	}
	assertFileUnchanged(t, declaration, declarationBytes, declarationMode, declarationMtime)
	assertFileUnchanged(t, adapter, adapterBytes, adapterMode, adapterMtime)
}
