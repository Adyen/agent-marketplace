package harnesscompile

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"testing"
)

// spec: hook-resources/tool-names-are-translated-per-target
func TestToolNamesAreTranslatedPerTarget(t *testing.T) {
	cases := []struct {
		name        string
		target      Target
		wantMatcher string
	}{
		{"Devin CLI anchors the exec tool", TargetDevin, "^exec$"},
		{"Codex anchors the Bash tool", TargetCodex, "^Bash$"},
		{"Gemini CLI anchors run_shell_command", TargetGemini, "^run_shell_command$"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hook := ir.NewHookWithMatcherOptions("guard", "PreToolUse", "Bash", "echo check", "command", nil, ir.SourceRef{})
			result, err := Compile(hook, tc.target)
			if err != nil {
				t.Fatalf("Compile(hook, %s): %v", tc.target, err)
			}
			if len(result.Artifacts) != 1 {
				t.Fatalf("want one artifact, got %d (diags: %+v)", len(result.Artifacts), result.Diagnostics)
			}
			scalars := hookJSONScalars(t, result)
			if !containsScalar(scalars, tc.wantMatcher) {
				t.Fatalf("want matcher %q; scalars = %v", tc.wantMatcher, scalars)
			}
			if containsScalar(scalars, "Bash") {
				t.Fatalf("untranslated matcher reached the artifact; scalars = %v", scalars)
			}
		})
	}
}
