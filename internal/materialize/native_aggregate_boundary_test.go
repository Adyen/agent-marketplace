package materialize

import (
	"bytes"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// spec: materialization/native-marker-merge-preserves-a-concurrent-input-generation
func TestImpliedPreviewMarkerAggregateMergeRetainsReadGeneration(t *testing.T) {
	for _, tc := range []rootBoundaryCase{
		{name: "factory", target: hcc.TargetFactory, repoRoot: ".factory", userRoot: ".factory", artifact: "mcp.json"},
		{name: "cursor", target: hcc.TargetCursor, repoRoot: ".cursor", userRoot: ".cursor", artifact: "mcp.json"},
		{name: "windsurf", target: hcc.TargetWindsurf, repoRoot: ".windsurf", userRoot: ".codeium/windsurf", artifact: "mcp_config.json"},
	} {
		for _, machine := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/machine=%v", tc.name, machine), func(t *testing.T) { testNativeMergeReadGeneration(t, tc, machine) })
		}
	}
}

func testNativeMergeReadGeneration(t *testing.T, tc rootBoundaryCase, machine bool) {
	home, repo := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	root, source := filepath.Join(repo, tc.repoRoot), config.RepoCommitted
	if machine {
		root, source = filepath.Join(home, tc.userRoot), config.UserPersonal
	}
	desired := nativeMCPResources(tc.target, source)
	installed, err := Run(t.Context(), repo, desired)
	if err != nil || diag.HasErrors(installed.Diags) {
		t.Fatalf("native marker install control failed: %+v %v", installed, err)
	}
	path := filepath.Join(root, tc.artifact)
	original, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(original, []byte("first")) {
		t.Fatalf("native marker control did not publish: %q %v", original, err)
	}
	retained := filepath.Join(t.TempDir(), "original.json")
	const concurrent = "{\n // concurrent handwritten edit\n \"mcpServers\": {\"manual\": {\"command\": \"inert concurrent value\"},\"second\":{\"_managed_by\":\"agent-marketplace\",\"command\":\"inert concurrent second\"}},\n \"theme\": \"concurrent\"\n}\n"
	var replacement os.FileInfo
	changed := false
	logger := slog.Default()
	t.Cleanup(func() { slog.SetDefault(logger) })
	slog.SetDefault(slog.New(sdkStaleReadObserver{Handler: slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}), mutate: func(phase, observed string) {
		if changed || phase != "sdk-merge-input" || observed != path {
			return
		}
		changed = true
		if err := os.Rename(path, retained); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(concurrent), 0o640); err != nil {
			t.Fatal(err)
		}
		var err error
		replacement, err = os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
	}}))
	preview := desired[1]
	preview.Implied = true
	desired = desired[:1]
	desired[0].Resource = ir.NewMcpServer("first", "inert updated command", nil, nil, nil, ir.SourceRef{})
	report, err := Run(t.Context(), repo, desired, WithImpliedPreview([]resolver.ResolvedArtifact{preview}))
	if !changed {
		t.Fatalf("actual native merge input boundary did not run: %+v %v", report, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != concurrent {
		t.Fatalf("native merge lost the concurrent generation: %q %v; report=%+v", data, err, report)
	}
	if err != nil || !hasDiagCode(report.Diags, "materialize.write.error") {
		t.Fatalf("native merge did not report generation refusal: %+v %v", report, err)
	}
	if after, err := os.Stat(path); err != nil || !os.SameFile(replacement, after) || replacement.Mode() != after.Mode() || !replacement.ModTime().Equal(after.ModTime()) {
		t.Fatalf("native merge changed concurrent metadata: %v", err)
	}
	if data, err := os.ReadFile(retained); err != nil || !bytes.Equal(data, original) {
		t.Fatalf("native merge changed retained original bytes: %q %v", data, err)
	}
	if stages, err := filepath.Glob(filepath.Join(root, ".tmp-*")); err != nil || len(stages) != 0 {
		t.Fatalf("native merge refusal left staging: %v %v", stages, err)
	}
	retry, err := Run(t.Context(), repo, desired, WithImpliedPreview([]resolver.ResolvedArtifact{preview}))
	if err != nil || diag.HasErrors(retry.Diags) {
		t.Fatalf("healthy native merge retry failed: %+v %v", retry, err)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Contains(data, []byte("inert updated command")) || !bytes.Contains(data, []byte("concurrent handwritten edit")) || !bytes.Contains(data, []byte("inert concurrent value")) || !bytes.Contains(data, []byte("inert concurrent second")) {
		t.Fatalf("native retry did not preserve edits and publish update: %q %v", data, err)
	}
}

// spec: materialization/native-marker-aggregate-refuses-replacement
func TestRunNativeAggregateEmptyDesiredRefusesUnsafeInventory(t *testing.T) {
	for _, target := range []hcc.Target{hcc.TargetClaude, hcc.TargetGemini} {
		for _, machine := range []bool{false, true} {
			for _, dryRun := range []bool{false, true} {
				for _, shape := range []string{"hardlink", "symlink", "dangling", "directory"} {
					t.Run(string(target)+"/"+map[bool]string{false: "repository", true: "machine"}[machine]+"/"+map[bool]string{false: "prune", true: "check"}[dryRun]+"/"+shape, func(t *testing.T) {
						repo, file, desired := nativeAggregateInventoryFixture(t, target, machine)
						installed, err := Run(t.Context(), repo, desired)
						if err != nil || diag.HasErrors(installed.Diags) {
							t.Fatalf("native installation control: %+v %v", installed, err)
						}
						before, err := os.ReadFile(file)
						if err != nil {
							t.Fatal(err)
						}
						assertNativeAggregateManagedControl(t, target, file, before)
						retained := filepath.Join(t.TempDir(), "retained.json")
						if shape == "hardlink" {
							if err := os.Link(file, retained); err != nil {
								t.Fatal(err)
							}
						} else {
							if err := os.Rename(file, retained); err != nil {
								t.Fatal(err)
							}
							switch shape {
							case "symlink":
								err = os.Symlink(retained, file)
							case "dangling":
								err = os.Symlink(filepath.Join(t.TempDir(), "absent.json"), file)
							case "directory":
								err = os.Mkdir(file, 0o750)
							}
							if err != nil {
								t.Fatal(err)
							}
						}
						retainedInfo, err := os.Stat(retained)
						if err != nil {
							t.Fatal(err)
						}
						leafInfo, err := os.Lstat(file)
						if err != nil {
							t.Fatal(err)
						}
						outputs := make(map[outputKey]bool)
						addExistingNativeAggregateKeys(repo, outputs)
						if !outputs[outputKey{target: target, machineScope: machine}] {
							t.Error("native discovery omitted refused inventory")
						}
						var options []RunOption
						if dryRun {
							options = append(options, WithDryRun())
						}
						report, err := Run(t.Context(), repo, nil, options...)
						if err != nil || !hasDiagCode(report.Diags, "materialize.write.error") || report.InSync() {
							t.Errorf("unsafe native inventory was reported as empty success: %+v %v", report, err)
						}
						assertNativeAggregateNoSuccess(t, report, target, file)
						assertNativeAggregateFilePreserved(t, retained, before, retainedInfo)
						assertNativeAggregateMetadataPreserved(t, file, leafInfo)
						if residue, err := filepath.Glob(filepath.Join(filepath.Dir(file), ".agent-marketplace-*")); err != nil || len(residue) != 0 {
							t.Fatalf("refusal staging residue: %v %v", residue, err)
						}
					})
				}
			}
		}
	}
}

func assertNativeAggregateManagedControl(t *testing.T, target hcc.Target, file string, data []byte) {
	t.Helper()
	if target != hcc.TargetGemini {
		if !bytes.Contains(data, []byte(`"_managed_by"`)) {
			t.Fatalf("%s managed native control missing in %s: %q", target, file, data)
		}
		return
	}
	document := nativeMCPDocument(t, data)
	servers, ok := document["mcpServers"].(map[string]any)
	if !ok || servers["first"] == nil || servers["second"] == nil {
		t.Fatalf("Gemini MCP control missing in %s: %v", file, document)
	}
	store, err := ownership.Open(filepath.Dir(file))
	if err != nil {
		t.Fatal(err)
	}
	proof, err := store.Proof(filepath.Base(file))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, id := range proof.OwnedIDs() {
		entry, ok := proof.Entry(id)
		if !ok || id.Kind != ownership.KindMcpServer || id.Container != "mcpServers" || seen[entry.Resource] {
			t.Fatalf("Gemini MCP ownership entry = %+v / %t", entry, ok)
		}
		seen[entry.Resource] = true
	}
	if len(seen) != 2 || !seen["first"] || !seen["second"] {
		t.Fatalf("Gemini MCP proof entries = %+v", seen)
	}
}

func nativeAggregateInventoryFixture(t *testing.T, target hcc.Target, machine bool) (string, string, []resolver.ResolvedArtifact) {
	t.Helper()
	home, repo := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	source, root, rel := config.RepoCommitted, repo, ".mcp.json"
	if machine {
		source, root, rel = config.UserPersonal, home, ".claude.json"
	}
	if target == hcc.TargetGemini {
		rel = filepath.Join(".gemini", "settings.json")
	}
	desired := nativeMCPServerResources(t, target, source)
	return repo, filepath.Join(root, rel), desired
}

func assertNativeAggregateMetadataPreserved(t *testing.T, file string, before os.FileInfo) {
	t.Helper()
	after, err := os.Lstat(file)
	if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("native aggregate metadata changed at %s: %v", file, err)
	}
}

func assertNativeAggregateFilePreserved(t *testing.T, file string, before []byte, info os.FileInfo) {
	t.Helper()
	after, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(after, before) {
		t.Fatalf("native aggregate bytes changed at %s: %q %v", file, after, err)
	}
	assertNativeAggregateMetadataPreserved(t, file, info)
}

func assertNativeAggregateNoSuccess(t *testing.T, report *Report, target hcc.Target, file string) {
	t.Helper()
	for _, root := range report.PerRoot {
		if root.Target != target {
			continue
		}
		for _, entries := range [][]string{root.Written, root.Removed, root.Skipped} {
			for _, rel := range entries {
				if filepath.Join(root.OutDir, rel) == file {
					t.Fatalf("refused aggregate reported successful: %+v", root)
				}
			}
		}
	}
}
