package materialize

import (
	"bytes"
	"context"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func hookReviewDiagCodes(report *Report) []string {
	var codes []string
	for _, d := range report.Diags {
		switch d.Code {
		case diag.CodeMaterializeHookReview, diag.CodeMaterializeHookReviewPending,
			diag.CodeMaterializeCodexTrustReview, diag.CodeMaterializeCodexTrustReviewPending:
			codes = append(codes, d.Code)
		}
	}
	sort.Strings(codes)
	return codes
}

func requireHookReviewCodes(t *testing.T, report *Report, want ...string) {
	t.Helper()
	got := hookReviewDiagCodes(report)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("review diagnostics = %v, want %v (all diags: %v)", got, want, report.Diags)
	}
}

func findHookChange(t *testing.T, changes []HookChange, marker string) HookChange {
	t.Helper()
	var found []HookChange
	for _, change := range changes {
		if bytes.Contains(change.Before, []byte(marker)) || bytes.Contains(change.After, []byte(marker)) {
			found = append(found, change)
		}
	}
	if len(found) != 1 {
		t.Fatalf("hook change rows matching %q = %d, want 1 (rows: %#v)", marker, len(found), changes)
	}
	return found[0]
}

func runHookReview(t *testing.T, repo string, target hcc.Target, machine bool, dryRun bool, providers ...resolver.ResolvedArtifact) *Report {
	t.Helper()
	resolved := nativeSupportResolve(t, target, machine, providers)
	opts := []RunOption{}
	if dryRun {
		opts = append(opts, WithDryRun())
	}
	report, err := Run(context.Background(), repo, resolved, opts...)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if hasErrorDiagnostics(report.Diags) {
		t.Fatalf("Run produced error diagnostics: %v", report.Diags)
	}
	return report
}

// spec: hook-resources/changed-hook-commands-are-listed-with-exact-values
func TestNativeHookReviewPromptPayloadListed(t *testing.T) {
	repo, _ := additiveSafetyEnv(t)
	registry := t.TempDir()
	additiveSafetyWrite(t, filepath.Join(registry, "hooks", "hooks.json"),
		`{"UserPromptSubmit":[{"hooks":[{"type":"prompt","prompt":"zqx-prompt-review-42a1 do it"}]}]}`)
	cat, err := catalog.Load(registry, "claude")
	if err != nil || len(cat.Entries) != 1 {
		t.Fatalf("prompt catalog: %v %v", cat, err)
	}
	provider := resolver.ResolvedArtifact{Entry: cat.Entries[0], RegistryURL: registry, CatalogKey: registry}
	report := runHookReview(t, repo, hcc.TargetClaude, false, false, provider)
	row := findHookChange(t, report.HookChanges, "zqx-prompt-review-42a1")
	if len(row.Before) != 0 || !bytes.Contains(row.After, []byte("zqx-prompt-review-42a1 do it")) {
		t.Fatalf("prompt row = %#v, want an added row carrying the exact prompt", row)
	}
	requireHookReviewCodes(t, report, diag.CodeMaterializeHookReview)
}

// spec: hook-resources/unchanged-hooks-produce-no-review
func TestNativeHookReviewSiblingMcpChangeStaysSilent(t *testing.T) {
	repo, _ := additiveSafetyEnv(t)
	report := runHookReview(t, repo, hcc.TargetGemini, false, false, cleanupMCPSelection(hcc.TargetGemini, "zqx-mcp-only")...)
	if len(report.HookChanges) != 0 {
		t.Fatalf("MCP-only sync hook changes = %#v, want none", report.HookChanges)
	}
	requireHookReviewCodes(t, report)
	settings, err := os.ReadFile(filepath.Join(repo, ".gemini", "settings.json"))
	if err != nil || !bytes.Contains(settings, []byte("zqx-mcp-only")) {
		t.Fatalf("gemini settings.json = %q, err %v — the MCP write must still happen", settings, err)
	}
}
