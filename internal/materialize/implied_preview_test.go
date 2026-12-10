package materialize

import (
	"context"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func previewSkill(t *testing.T, name string, machine bool) resolver.ResolvedArtifact {
	art := cleanupLinkSkill(t, name, machine, hcc.TargetDevin)
	art.RequiredBy = []resolver.ResourceRef{{Kind: ir.KindSkill, Name: "parent"}}
	return art
}

func mcpArtifact(name string, machine bool, targets ...hcc.Target) resolver.ResolvedArtifact {
	source := config.RepoCommitted
	if machine {
		source = config.UserPersonal
	}
	return resolver.ResolvedArtifact{
		Entry:     catalog.Entry{Name: name, Kind: ir.KindMcpServer, Resource: ir.NewMcpServer(name, name+"-binary", nil, nil, nil, ir.SourceRef{})},
		Source:    source,
		Harnesses: targets,
	}
}

func requiredMCP(name string, machine bool, targets ...hcc.Target) resolver.ResolvedArtifact {
	art := mcpArtifact(name, machine, targets...)
	art.RequiredBy = []resolver.ResourceRef{{Kind: ir.KindSkill, Name: "parent"}}
	return art
}

func runPreview(t *testing.T, repo string, resolved, preview []resolver.ResolvedArtifact, opts ...RunOption) *Report {
	t.Helper()
	opts = append(opts, WithImpliedPreview(preview))
	report, err := Run(context.Background(), repo, resolved, opts...)
	if err != nil {
		t.Fatalf("Run(preview) error = %v", err)
	}
	return report
}

// spec: materialization/preview-preserves-existing-owned-file-and-link-paths
func TestImpliedPreviewPreservesExistingSkillLink(t *testing.T) {
	repo, _ := devinEnv(t)
	helper := previewSkill(t, "helper", false)
	seedCleanupLinks(t, repo, helper)
	link := filepath.Join(repo, ".devin", "skills", "helper")
	targetBefore, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	statBefore, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}

	selected := cleanupLinkSkill(t, "parent", false, hcc.TargetDevin)
	runPreview(t, repo, []resolver.ResolvedArtifact{selected}, []resolver.ResolvedArtifact{helper})

	targetAfter, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("preview output was not retained: %v", err)
	}
	if targetAfter != targetBefore {
		t.Fatalf("preview link retargeted: %q -> %q", targetBefore, targetAfter)
	}
	if statAfter, err := os.Lstat(link); err != nil || !os.SameFile(statAfter, statBefore) || !statAfter.ModTime().Equal(statBefore.ModTime()) {
		t.Fatalf("preview link rewritten: %v", err)
	}
	missing := previewSkill(t, "missing", false)
	runPreview(t, repo, []resolver.ResolvedArtifact{selected}, []resolver.ResolvedArtifact{helper, missing})
	if _, err := os.Lstat(filepath.Join(repo, ".devin", "skills", "missing")); !os.IsNotExist(err) {
		t.Fatalf("preview created a missing output: %v", err)
	}
	runPreview(t, repo, []resolver.ResolvedArtifact{selected}, []resolver.ResolvedArtifact{helper}, WithDryRun())
	if _, err := os.Readlink(link); err != nil {
		t.Fatalf("dry-run preview dropped the retained output: %v", err)
	}
}

// spec: materialization/preview-retention-does-not-suppress-unrelated-pruning
func TestImpliedPreviewKeepsUnrelatedStalePruning(t *testing.T) {
	repo, _ := devinEnv(t)
	keep := previewSkill(t, "keep", false)
	stale := cleanupLinkSkill(t, "stale", false, hcc.TargetDevin)
	seedCleanupLinks(t, repo, keep, stale)

	selected := cleanupLinkSkill(t, "parent", false, hcc.TargetDevin)
	runPreview(t, repo, []resolver.ResolvedArtifact{selected}, []resolver.ResolvedArtifact{keep})

	if _, err := os.Lstat(filepath.Join(repo, ".devin", "skills", "keep")); err != nil {
		t.Fatalf("preview output pruned: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(repo, ".devin", "skills", "stale")); !os.IsNotExist(err) {
		t.Fatalf("unrelated stale output retained: %v", err)
	}
}

// spec: materialization/removing-the-last-requiring-selection-ends-preview-retention
func TestImpliedPreviewRetentionEndsWithLastRequirer(t *testing.T) {
	repo, _ := devinEnv(t)
	keep := previewSkill(t, "keep", false)
	seedCleanupLinks(t, repo, keep)
	selected := cleanupLinkSkill(t, "parent", false, hcc.TargetDevin)

	runPreview(t, repo, []resolver.ResolvedArtifact{selected}, []resolver.ResolvedArtifact{keep})
	if _, err := os.Lstat(filepath.Join(repo, ".devin", "skills", "keep")); err != nil {
		t.Fatalf("preview output pruned while still required: %v", err)
	}

	runPreview(t, repo, []resolver.ResolvedArtifact{selected}, nil)
	if _, err := os.Lstat(filepath.Join(repo, ".devin", "skills", "keep")); !os.IsNotExist(err) {
		t.Fatalf("output retained after the last requirer disappeared: %v", err)
	}
}

// spec: materialization/preview-preserves-existing-aggregate-identity-without-adoption
func TestImpliedPreviewGeminiNativeRetainsOwnedMCP(t *testing.T) {
	repo, home := devinEnv(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	keep := requiredMCP("keep", true, hcc.TargetGemini)
	stale := mcpArtifact("stale", true, hcc.TargetGemini)
	report, err := Run(context.Background(), repo, []resolver.ResolvedArtifact{keep, stale})
	if err != nil || report == nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("seed=%#v err=%v", report, err)
		return
	}
	settings := filepath.Join(home, ".gemini", "settings.json")
	if _, err := os.Stat(settings); err != nil {
		t.Fatalf("seed settings missing: %v", err)
	}
	selected := cleanupLinkSkill(t, "parent", true, hcc.TargetGemini)
	report = runPreview(t, repo, []resolver.ResolvedArtifact{selected}, []resolver.ResolvedArtifact{keep})
	requireNoErrorDiags(t, report.Diags)
	raw := readFileString(t, settings)
	if !strings.Contains(raw, `"keep"`) {
		t.Fatalf("preview identity pruned from shared Gemini settings:\n%s", raw)
	}
	if strings.Contains(raw, `"stale"`) {
		t.Fatalf("unrelated stale entry survived preview retention:\n%s", raw)
	}
}

// spec: materialization/preview-preservation-does-not-weaken-fail-closed-ownership-or-aggregate-handling
func TestImpliedPreviewNilResourceBlocksWholeKeyMachineScope(t *testing.T) {
	repo, home := devinEnv(t)
	staleMachine := cleanupLinkSkill(t, "zzmachine", true, hcc.TargetDevin)
	seedCleanupLinks(t, repo, staleMachine)
	stalePath := filepath.Join(devinUserRoot(home), "skills", "zzmachine")
	if _, err := os.Lstat(stalePath); err != nil {
		t.Fatalf("positive machine seed missing at %s: %v", stalePath, err)
	}
	nilPreview := cleanupLinkSkill(t, "nilres", false, hcc.TargetDevin)
	nilPreview.RequiredBy = []resolver.ResourceRef{{Kind: ir.KindSkill, Name: "parent"}}
	nilPreview.Resource = nil
	selected := cleanupLinkSkill(t, "parent", true, hcc.TargetDevin)
	report := runPreview(t, repo, []resolver.ResolvedArtifact{selected}, []resolver.ResolvedArtifact{nilPreview}, WithMachineScopeOnly())
	requireNoErrorDiags(t, report.Diags)
	if _, statErr := os.Lstat(filepath.Join(devinUserRoot(home), "skills", "parent")); statErr != nil {
		t.Fatalf("machine selection not materialized under repo-scoped preview failure: %v", statErr)
	}
	if _, statErr := os.Lstat(stalePath); !os.IsNotExist(statErr) {
		t.Fatalf("repo preview failure blocked machine ordinary prune: %v", statErr)
	}
}
