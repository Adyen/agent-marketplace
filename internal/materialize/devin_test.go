package materialize

import (
	"context"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/harness"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// devinEnv isolates HOME, the cache, and the ownership state root so a Devin
// materialization test can never read or write the developer's real files.
// Ownership state lives outside the repo and outside the cache by design (plan,
// "Durable state"), so it needs its own explicit redirection.
func devinEnv(t *testing.T) (repoRoot, home string) {
	t.Helper()
	repoRoot = t.TempDir()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(t.TempDir(), "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	return repoRoot, home
}

func devinResolved(t *testing.T, name string, resource ir.Resource, machineScope bool) resolver.ResolvedArtifact {
	t.Helper()
	if hook, ok := resource.(*ir.Hook); ok {
		if strings.Contains(hook.Command, "${CLAUDE_PLUGIN_ROOT}") {
			t.Fatal("Hook support commands require an explicit source-backed support fixture")
		}
		return ingestedHookFixture(t, devinSource(machineScope), hcc.TargetDevin, name, hook, nil)
	}
	return devinResolvedResource(name, resource, machineScope)
}

func devinSource(machineScope bool) config.Source {
	if machineScope {
		return config.UserPersonal
	}
	return config.RepoCommitted
}

func devinResolvedResource(name string, resource ir.Resource, machineScope bool) resolver.ResolvedArtifact {
	return resolver.ResolvedArtifact{
		Entry:     catalog.Entry{Name: name, Resource: resource},
		Source:    devinSource(machineScope),
		Harnesses: []hcc.Target{hcc.TargetDevin},
	}
}

func devinProjectRoot(repoRoot string) string { return filepath.Join(repoRoot, ".devin") }

func devinUserRoot(home string) string { return filepath.Join(home, ".config", "devin") }

func readFileString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func findDiag(diags []diag.Diagnostic, code string) (diag.Diagnostic, bool) {
	for _, d := range diags {
		if d.Code == code {
			return d, true
		}
	}
	return diag.Diagnostic{}, false
}

func requireNoErrorDiags(t *testing.T, diags []diag.Diagnostic) {
	t.Helper()
	for _, d := range diags {
		if d.Severity == diag.SeverityError {
			t.Fatalf("unexpected error diagnostic %s: %s", d.Code, d.Message)
		}
	}
}

// TestDevinUnmanagedMcpCollisionIsPreserved pins "unmanaged collisions are
// preserved": the existing entry is neither overwritten nor deleted, and only
// the generated entry fails.
// spec: owned-entry-reconciliation/handwritten-entries-remain-unmanaged
// spec: owned-entry-reconciliation/unmanaged-collision-fails-only-the-generated-entry
func TestDevinUnmanagedMcpCollisionIsPreserved(t *testing.T) {
	repoRoot, _ := devinEnv(t)
	root := devinProjectRoot(repoRoot)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	original := `{
  "mcpServers": {
    "collide": { "command": "hand-written-binary" }
  }
}
`
	mcpPath := filepath.Join(root, harness.DevinMcpConfigFile)
	if err := os.WriteFile(mcpPath, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	resolved := []resolver.ResolvedArtifact{
		devinResolved(t, "collide", ir.NewMcpServer("collide", "generated-binary", nil, nil, nil, ir.SourceRef{}), false),
		devinResolved(t, "fine", ir.NewMcpServer("fine", "other-binary", nil, nil, nil, ir.SourceRef{}), false),
	}
	report, err := Run(context.Background(), repoRoot, resolved)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	d, ok := findDiag(report.Diags, diag.CodeOwnershipUnmanagedKey)
	if !ok {
		t.Fatalf("expected %s, got %v", diag.CodeOwnershipUnmanagedKey, report.Diags)
	}
	if d.Severity != diag.SeverityWarning {
		t.Fatalf("%s severity = %v, want warning", d.Code, d.Severity)
	}
	if !strings.Contains(d.Message, "collide") {
		t.Fatalf("collision diagnostic does not name the colliding key: %s", d.Message)
	}

	patched := readFileString(t, mcpPath)
	if !strings.Contains(patched, "hand-written-binary") {
		t.Fatalf("the unmanaged entry was overwritten:\n%s", patched)
	}
	if strings.Contains(patched, "generated-binary") {
		t.Fatalf("the generated entry won a collision it must lose:\n%s", patched)
	}
	// The sibling resource still commits: "valid resources/files commit despite
	// sibling errors".
	if !strings.Contains(patched, "other-binary") {
		t.Fatalf("the non-colliding sibling entry was not written:\n%s", patched)
	}
}

// TestDevinStaleProvenEntryPrunesAndUnmanagedNeverDoes pins "Only stale PROVEN
// entries prune" from both directions.
// spec: owned-entry-reconciliation/stale-owned-entries-are-pruned
func TestDevinStaleProvenEntryPrunesAndUnmanagedNeverDoes(t *testing.T) {
	repoRoot, _ := devinEnv(t)
	root := devinProjectRoot(repoRoot)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	mcpPath := filepath.Join(root, harness.DevinMcpConfigFile)
	if err := os.WriteFile(mcpPath, []byte("{\n  \"mcpServers\": {\n    \"handwritten\": { \"command\": \"user-binary\" }\n  }\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	withEntry := []resolver.ResolvedArtifact{
		devinResolved(t, "managed", ir.NewMcpServer("managed", "managed-binary", nil, nil, nil, ir.SourceRef{}), false),
	}
	if report, err := Run(context.Background(), repoRoot, withEntry); err != nil {
		t.Fatalf("first Run: %v", err)
	} else {
		requireNoErrorDiags(t, report.Diags)
	}
	if got := readFileString(t, mcpPath); !strings.Contains(got, "managed-binary") {
		t.Fatalf("managed entry was not written:\n%s", got)
	}

	// Deselect the resource. The proven owned entry prunes; the handwritten one
	// is untouched because it was never ours.
	report, err := Run(context.Background(), repoRoot, nil)
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	requireNoErrorDiags(t, report.Diags)
	got := readFileString(t, mcpPath)
	if strings.Contains(got, "managed-binary") {
		t.Fatalf("stale proven owned entry was not pruned:\n%s", got)
	}
	if !strings.Contains(got, "user-binary") {
		t.Fatalf("handwritten entry was pruned; only PROVEN entries may prune:\n%s", got)
	}
}

// TestDevinMissingOwnershipStateNeverPrunes pins the fail-closed direction:
// "Missing or corrupt ownership state makes all existing aggregate entries
// unmanaged", so nothing is pruned even for an entry we really did write.
// spec: owned-entry-reconciliation/missing-ownership-state-preserves-everything
func TestDevinMissingOwnershipStateNeverPrunes(t *testing.T) {
	repoRoot, _ := devinEnv(t)
	root := devinProjectRoot(repoRoot)
	mcpPath := filepath.Join(root, harness.DevinMcpConfigFile)

	withEntry := []resolver.ResolvedArtifact{
		devinResolved(t, "managed", ir.NewMcpServer("managed", "managed-binary", nil, nil, nil, ir.SourceRef{}), false),
	}
	if _, err := Run(context.Background(), repoRoot, withEntry); err != nil {
		t.Fatalf("first Run: %v", err)
	}

	// Destroy the durable authority, keeping the aggregate exactly as written.
	stateRoot := os.Getenv("XDG_STATE_HOME")
	if err := os.RemoveAll(filepath.Join(stateRoot, "agent-marketplace", "ownership")); err != nil {
		t.Fatal(err)
	}

	if _, err := Run(context.Background(), repoRoot, nil); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if got := readFileString(t, mcpPath); !strings.Contains(got, "managed-binary") {
		t.Fatalf("an entry was pruned without proof of ownership:\n%s", got)
	}
}

// TestDevinDriftedOwnedEntryIsReplaced pins "Manual edits to a proven owned
// entry are reported as drift and replaced from marketplace configuration".
// spec: owned-entry-reconciliation/drifted-owned-entry-is-restored
func TestDevinDriftedOwnedEntryIsReplaced(t *testing.T) {
	repoRoot, _ := devinEnv(t)
	root := devinProjectRoot(repoRoot)
	mcpPath := filepath.Join(root, harness.DevinMcpConfigFile)

	resolved := []resolver.ResolvedArtifact{
		devinResolved(t, "drifter", ir.NewMcpServer("drifter", "correct-binary", nil, nil, nil, ir.SourceRef{}), false),
	}
	if _, err := Run(context.Background(), repoRoot, resolved); err != nil {
		t.Fatalf("first Run: %v", err)
	}

	edited := strings.ReplaceAll(readFileString(t, mcpPath), "correct-binary", "hand-edited-binary")
	if err := os.WriteFile(mcpPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}

	report, err := Run(context.Background(), repoRoot, resolved)
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	d, ok := findDiag(report.Diags, diag.CodeOwnershipEntryDrift)
	if !ok {
		t.Fatalf("expected %s, got %v", diag.CodeOwnershipEntryDrift, report.Diags)
	}
	if d.Severity != diag.SeverityWarning {
		t.Fatalf("%s severity = %v, want warning", d.Code, d.Severity)
	}
	got := readFileString(t, mcpPath)
	if strings.Contains(got, "hand-edited-binary") || !strings.Contains(got, "correct-binary") {
		t.Fatalf("drifted owned entry was not replaced from configuration:\n%s", got)
	}
}

// TestDevinHandwrittenHooksKeepOrderAndSatisfyIdenticalDesiredEntries covers two
// plan rules at once: "Handwritten hooks keep their relative order and execute
// before generated hooks" and "One semantically identical unmanaged hook may
// satisfy any number of selected marketplace resources without duplication".
// spec: hook-resources/handwritten-devin-hooks-keep-order-and-satisfy-identical-entries
func TestDevinHandwrittenHooksKeepOrderAndSatisfyIdenticalDesiredEntries(t *testing.T) {
	repoRoot, _ := devinEnv(t)
	root := devinProjectRoot(repoRoot)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	hooksPath := filepath.Join(root, harness.DevinProjectHooksFile)
	original := `{
  "PostToolUse": [
    { "hooks": [{ "command": "first-handwritten", "type": "command" }] },
    { "hooks": [{ "command": "second-handwritten", "type": "command" }] }
  ]
}
`
	if err := os.WriteFile(hooksPath, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	resolved := []resolver.ResolvedArtifact{
		devinResolved(t, "gen", ir.NewHook("gen", "PostToolUse", "generated", "command", nil, ir.SourceRef{}), false),
		// Semantically identical to the first handwritten entry.
		devinResolved(t, "dup", ir.NewHook("dup", "PostToolUse", "first-handwritten", "command", nil, ir.SourceRef{}), false),
	}
	report, err := Run(context.Background(), repoRoot, resolved)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	requireNoErrorDiags(t, report.Diags)

	if d, ok := findDiag(report.Diags, diag.CodeMaterializeDevinHookSatisfiedByUnmanaged); !ok {
		t.Fatalf("expected %s, got %v", diag.CodeMaterializeDevinHookSatisfiedByUnmanaged, report.Diags)
	} else if d.Severity != diag.SeverityWarning || d.Resource != "dup" {
		t.Fatalf("%s = severity %v resource %q, want warning/\"dup\"", d.Code, d.Severity, d.Resource)
	}

	patched := readFileString(t, hooksPath)
	if strings.Count(patched, "first-handwritten") != 1 {
		t.Fatalf("an identical handwritten hook was duplicated:\n%s", patched)
	}
	first := strings.Index(patched, "first-handwritten")
	second := strings.Index(patched, "second-handwritten")
	generated := strings.Index(patched, "generated")
	if first >= second || second >= generated {
		t.Fatalf("handwritten hooks must keep their relative order and precede generated hooks:\n%s", patched)
	}
}
