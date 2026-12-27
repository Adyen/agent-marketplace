package materialize

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
)

func diagCodesFor(report *Report) []string {
	if report == nil {
		return nil
	}
	out := make([]string, 0, len(report.Diags))
	for _, d := range report.Diags {
		out = append(out, d.Code)
	}
	return out
}

func hasDiagCodeFor(report *Report, code string) bool {
	if report == nil {
		return false
	}
	for _, d := range report.Diags {
		if d.Code == code {
			return true
		}
	}
	return false
}

// spec: hook-resources/postponed-pruning-is-reported
func TestHookSupportPrunePostponedIsReported(t *testing.T) {
	repo, _ := additiveSafetyEnv(t)
	good := nativeSupportSource(t, "claude", "hooks/hooks.json",
		bundleRootHookFiles("${CLAUDE_PLUGIN_ROOT}/hooks/scripts/check.sh", nil))
	modes := config.MaterializationModes{Project: config.MaterializationModeFile, Machine: config.MaterializationModeFile}

	seeded := nativeSupportResolve(t, hcc.TargetDevin, false, []resolver.ResolvedArtifact{good})
	report, err := Run(context.Background(), repo, seeded, WithMaterializationModes(modes))
	if err != nil || report == nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("seed run: %v / %v", err, diagCodesFor(report))
	}
	devinRoot := filepath.Join(repo, ".devin")
	supportDirs := hookSupportGlob(t, devinRoot, "hook-support", "*", "*")
	if len(supportDirs) != 1 {
		t.Fatalf("support dirs = %v", supportDirs)
	}
	supportDir := supportDirs[0]
	newFile := filepath.Join(supportDir, "hooks", "scripts", "check.sh")
	oldFile := filepath.Join(supportDir, "scripts", "check.sh")
	regressSupportLayoutForTarget(t, repo, devinRoot, supportDir, newFile, oldFile, hcc.TargetDevin)

	// A factory hook whose matcher names a Claude-only tool is refused for the
	// devin target, so the target now has a skipped resource.
	bad := nativeSupportSource(t, "factory", ".factory/hooks.json", map[string]string{
		".factory/hooks.json": `{"PostToolUse":[{"matcher":"Edit|Create|MultiEdit","hooks":[{"type":"command","command":"echo guard"}]}]}`,
	})
	withSkip := nativeSupportResolve(t, hcc.TargetDevin, false, []resolver.ResolvedArtifact{good, bad})
	report, err = Run(context.Background(), repo, withSkip, WithMaterializationModes(modes))
	if err != nil {
		t.Fatalf("run with a skipped resource: %v", err)
	}
	if !hasDiagCodeFor(report, "hook.matcher-untranslatable") {
		t.Fatalf("expected the matcher refusal, got %v", diagCodesFor(report))
	}
	if _, statErr := os.Lstat(oldFile); statErr != nil {
		t.Fatalf("the postponed stale support file is gone: %v", statErr)
	}
	if !hasDiagCodeFor(report, "materialize.prune-postponed") {
		t.Fatalf("postponed pruning was silent, diagnostics were %v", diagCodesFor(report))
	}
}

// regressSupportLayoutForTarget moves an installed support file back to the
// folder-relative layout an earlier release wrote, manifest entry included, so
// the next run has a relocation to perform.
func regressSupportLayoutForTarget(t *testing.T, repo, targetRoot, supportDir, newFile, oldFile string, target hcc.Target) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(oldFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(newFile, oldFile); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(supportDir, "hooks")); err != nil {
		t.Fatal(err)
	}
	manifest, err := loadPortableState(repo, false)
	if err != nil {
		t.Fatal(err)
	}
	rel := func(p string) string {
		r, relErr := filepath.Rel(targetRoot, p)
		if relErr != nil {
			t.Fatal(relErr)
		}
		return filepath.ToSlash(r)
	}
	entry, ok := manifest.entry(target, rel(newFile))
	if !ok {
		t.Fatalf("seed manifest lacks %q", rel(newFile))
	}
	manifest.add(target, rel(oldFile), entry.Digest)
	manifest.remove(target, rel(newFile))
	if err := manifest.save(false); err != nil {
		t.Fatal(err)
	}
}
