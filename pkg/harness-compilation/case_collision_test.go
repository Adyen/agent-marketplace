package harnesscompile

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

// spec: harness-compilation/case-only-name-collisions-are-refused-portably
func TestCaseOnlyNameCollisionsAreRefusedPortably(t *testing.T) {
	src := fstest.MapFS{
		".codex/agents/a.toml": {Data: []byte("name = \"Foo\"\ndescription = \"First\"\ndeveloper_instructions = \"First.\"\n")},
		".codex/agents/b.toml": {Data: []byte("name = \"foo\"\ndescription = \"Second\"\ndeveloper_instructions = \"Second.\"\n")},
		".codex/agents/c.toml": {Data: []byte("name = \"bar\"\ndescription = \"Third\"\ndeveloper_instructions = \"Third.\"\n")},
	}
	result, err := Convert(src, HarnessCodex, TargetCodex)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, a := range result.Artifacts {
		paths = append(paths, a.Path)
		if strings.EqualFold(a.Path, ".codex/agents/foo.toml") {
			t.Fatalf("case-only collision emitted %s", a.Path)
		}
	}
	if !strings.Contains(strings.Join(paths, "\n"), ".codex/agents/bar.toml") {
		t.Fatalf("unrelated agent was not emitted: %v", paths)
	}
	var conflict *Diagnostic
	for i, d := range result.Diagnostics {
		if d.Code == diag.CodeBundleConflictDuplicateArtifactPath {
			conflict = &result.Diagnostics[i]
		}
	}
	if conflict == nil || !strings.Contains(conflict.Message, "Foo.toml") || !strings.Contains(conflict.Message, "foo.toml") {
		t.Fatalf("missing case-only conflict naming both paths: %+v", result.Diagnostics)
	}
}

// spec: harness-compilation/unicode-case-folded-paths-collide
func TestUnicodeCaseFoldedPathsCollide(t *testing.T) {
	outputs := []resourceOutput{
		{kind: ir.KindSkill, name: "first", artifacts: []Artifact{{Path: "shared/notes-σ.md"}}},
		{kind: ir.KindSkill, name: "second", artifacts: []Artifact{{Path: "shared/notes-ς.md"}}},
		{kind: ir.KindSkill, name: "third", artifacts: []Artifact{{Path: "shared/other.md"}}},
	}
	artifacts, diagnostics, skipped := resolveArtifactPathConflicts(outputs, TargetClaude)
	if len(artifacts) != 1 || artifacts[0].Path != "shared/other.md" || len(skipped) != 2 {
		t.Fatalf("sigma and final sigma paths were not refused: artifacts=%+v skipped=%+v", artifacts, skipped)
	}
	if len(diagnostics) != 1 || diagnostics[0].Code != diag.CodeBundleConflictDuplicateArtifactPath || !strings.Contains(diagnostics[0].Message, "σ") || !strings.Contains(diagnostics[0].Message, "ς") {
		t.Fatalf("missing conflict naming both paths: %+v", diagnostics)
	}
	out := t.TempDir()
	direct := &Result{Artifacts: []Artifact{{Path: "shared/notes-σ.md", Bytes: []byte("first")}, {Path: "shared/notes-ς.md", Bytes: []byte("first")}}}
	if _, err := Materialize(direct, out); err == nil || !strings.Contains(err.Error(), "differ only in letter case") {
		t.Fatalf("Materialize accepted case-folded duplicate paths: %v", err)
	}
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("Materialize wrote output before refusing: %v", entries)
	}
}
