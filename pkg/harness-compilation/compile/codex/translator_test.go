package codex

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/compile"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir/ext"
	"strings"
	"testing"
)

// spec: hook-resources/negative-timeouts-are-refused-on-every-target
func TestHookSuppressesNegativeTimeout(t *testing.T) {
	hook := ir.NewHookWithMatcherOptions("check", "PreToolUse", "", "./check", "command", nil, ir.SourceRef{}, ir.WithHookTimeout(-1))
	result, err := compile.Compile(hook, compile.TargetCodex)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Artifacts) != 0 || !diag.HasErrors(result.Diagnostics) {
		t.Fatalf("result = %#v, want negative timeout suppressed", result)
	}
}

// spec: hook-resources/codex-caps-sessionend-timeouts
func TestNativeSessionEndCapsTimeout(t *testing.T) {
	hook := ir.NewHookWithMatcherOptions("cleanup", "SessionEnd", "", "./cleanup", "command", nil, ir.SourceRef{}, ir.WithHookTimeout(30))
	hook.Ext.Codex = &ext.Codex{NativeHook: true}
	result, err := compile.Compile(hook, compile.TargetCodex)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Artifacts) != 1 || !strings.Contains(string(result.Artifacts[0].Bytes), `"timeout":3`) || !hasDiagnostic(result.Diagnostics, diag.CodeCodexFieldDropped) || diag.HasErrors(result.Diagnostics) {
		t.Fatalf("result = %#v, want timeout capped at three seconds plus normalization warning", result)
	}
}

// spec: hook-resources/codex-and-windsurf-repository-commands-use-their-documented-base
func TestHookPluginRootResolution(t *testing.T) {
	hook := ir.NewHook("check", "PreToolUse", "${CLAUDE_PLUGIN_ROOT}/check.sh", "command", nil, ir.SourceRef{})
	resolved, err := compile.Compile(hook, compile.TargetCodex, compile.WithPluginRoot("/plugins/demo"))
	if err != nil {
		t.Fatal(err)
	}
	// At repository scope the plugin-root token resolves to the documented
	// git-root expression followed by the support directory's relative path.
	if got := string(resolved.Artifacts[0].Bytes); !strings.Contains(got, `git rev-parse --show-toplevel`) || !strings.Contains(got, "plugins/demo/check.sh") || strings.Contains(got, "CLAUDE_PLUGIN_ROOT") {
		t.Fatalf("resolved hook = %s", got)
	}

	// Without a support directory the token cannot resolve to a native path,
	// so the hook is refused rather than emitting a plugin-only variable.
	unresolved, err := compile.Compile(hook, compile.TargetCodex)
	if err != nil {
		t.Fatal(err)
	}
	if len(unresolved.Artifacts) != 0 || !hasDiagnostic(unresolved.Diagnostics, diag.CodeHookSupportPathUnrepresentable) {
		t.Fatalf("unresolved hook result = %#v", unresolved)
	}
}

func hasDiagnostic(diagnostics []diag.Diagnostic, code string) bool {
	for _, diagnostic := range diagnostics {
		if diagnostic.Code == code {
			return true
		}
	}
	return false
}
