package harnesscompile

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"testing"
	"testing/fstest"
)

func readerSubagent(fields string) fstest.MapFS {
	return fstest.MapFS{"agents/reader.md": {Data: []byte("---\nname: reader\ndescription: Reader\n" + fields + "\n---\nRead carefully.\n")}}
}

// spec: harness-compilation/cursor-source-subagent-tool-strings-become-separate-tools
func TestCursorSourceSubagentToolStringsBecomeSeparateTools(t *testing.T) {
	t.Parallel()
	src := fstest.MapFS{".cursor/agents/reader.md": {Data: []byte("---\nname: reader\ndescription: Reader\ntools: Read, Grep\n---\nRead carefully.\n")}}
	result, err := Convert(src, HarnessCursor, TargetClaude)
	if err != nil {
		t.Fatal(err)
	}
	if foreignToolHasDiagnostic(result, diag.CodeSubagentClaudeToolUnknown) {
		t.Fatalf("Cursor tool string suppressed on Claude: %+v", result.Diagnostics)
	}
	requireNativeSubagentTools(t, result, "tools", []string{"Read", "Grep"})
}

// spec: harness-compilation/parentheses-keep-a-scoped-subagent-tool-in-one-piece
func TestParenthesesKeepAScopedSubagentToolInOnePiece(t *testing.T) {
	t.Parallel()
	for name, fields := range map[string]string{
		"string": "tools: Agent(worker, researcher), Read",
		"list":   "tools:\n  - Agent(worker, researcher)\n  - Read",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result, err := Convert(readerSubagent(fields), HarnessClaude, TargetClaude)
			if err != nil {
				t.Fatal(err)
			}
			requireNativeSubagentTools(t, result, "tools", []string{"Agent(worker, researcher)", "Read"})
		})
	}
}

// spec: harness-compilation/a-backslash-makes-the-next-character-literal
func TestBackslashMakesTheNextCharacterLiteral(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		fields string
		want   []string
	}{
		{`tools: Bash(echo \)), Read`, []string{`Bash(echo \))`, "Read"}},
		{`tools: Read, Bash(a\), b)`, []string{"Read", `Bash(a\), b)`}},
		{`tools: Read\, Grep`, []string{`Read\, Grep`}},
	} {
		t.Run(tc.fields, func(t *testing.T) {
			t.Parallel()
			result, err := Convert(readerSubagent(tc.fields), HarnessClaude, TargetClaude)
			if err != nil {
				t.Fatal(err)
			}
			requireNativeSubagentTools(t, result, "tools", tc.want)
		})
	}
}
