package harnesscompile

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"testing"
)

// nativeCommandHook builds a command hook carrying sourceHarness's native
// spelling so same-harness resolution applies.
func nativeCommandHook(sourceHarness, name, event, matcher, command string) *ir.Hook {
	return ir.NewHookWithMatcherOptions(name, event, matcher, command, "command", nil, ir.SourceRef{}, ir.WithHookSource(sourceHarness))
}

// spec: hook-resources/no-plugin-only-variable-or-cache-path-is-emitted
func TestNativeSameHarnessPluginDataRefusal(t *testing.T) {
	for _, reference := range []string{"${PLUGIN_DATA}", "${CLAUDE_PLUGIN_DATA}"} {
		t.Run(reference, func(t *testing.T) {
			command := reference + "/payload.bin"
			hook := nativeCommandHook("codex", "guard", "PreToolUse", "Bash", command)
			refuseHook(t, TargetCodex, hook, "hook.env-unrepresentable", WithPluginRoot("hook-support/source/guard"), WithScope(ScopeProject))
		})
	}
}
