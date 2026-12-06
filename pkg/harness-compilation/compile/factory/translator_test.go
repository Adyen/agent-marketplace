package factory

import (
	"encoding/json"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/compile"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"strings"
	"testing"
)

// --- Helper: find artifact by path ---
func findArtifactByPath(arts []artifact.Artifact, path string) *artifact.Artifact {
	for i := range arts {
		if arts[i].Path == path {
			return &arts[i]
		}
	}
	return nil
}

// hasDiagnostic returns true if diags contains a diagnostic with the given code.
func hasDiagnostic(diags []diag.Diagnostic, code string) bool {
	for _, d := range diags {
		if d.Code == code {
			return true
		}
	}
	return false
}

// --- Factory Hook test (~ translated) ---
// spec: hook-resources/repository-scope-commands-use-the-project-directory-variable
func TestFactoryHook_CommandType(t *testing.T) {
	hook := ir.NewHook("pre-tool-command", "PreToolUse", "${CLAUDE_PLUGIN_ROOT}/run.sh", "command", map[string]any{}, ir.SourceRef{File: "hooks/hooks.json", Line: 0})

	result, err := compile.Compile(hook, compile.TargetFactory, compile.WithPluginRoot("/plugins/acme"))
	if err != nil {
		t.Fatalf("Compile(hook, factory) error: %v", err)
	}
	if hasDiagnostic(result.Diagnostics, diag.CodeHookFactoryNonCommandTypeDropped) {
		t.Error("command-type hook should not emit non-command-type-dropped diagnostic")
	}

	hookArt := findArtifactByPath(result.Artifacts, "hooks/hooks.json")
	if hookArt == nil {
		t.Fatal("missing artifact hooks/hooks.json")
	}
	if !hookArt.Fragment {
		t.Error("hooks.json artifact should be a fragment")
	}

	// Under the catalog-driven resolver the plugin-root token resolves to the
	// installed support directory behind Factory's project-directory variable;
	// no plugin-only variable may reach the artifact.
	// Factory hooks.json format: { "<event>": [{ "matcher": ..., "hooks": [{ "type": ..., "command": ... }] }] }
	var hookData map[string]any
	if err := json.Unmarshal(hookArt.Bytes, &hookData); err != nil {
		t.Fatalf("hooks.json is not valid JSON: %v", err)
	}
	rules := hookData["PreToolUse"].([]any)
	ruleGroup := rules[0].(map[string]any)
	hooksArr := ruleGroup["hooks"].([]any)
	hookEntry := hooksArr[0].(map[string]any)
	cmd := hookEntry["command"].(string)
	if !strings.Contains(cmd, "$FACTORY_PROJECT_DIR") {
		t.Errorf("hook command = %q, want the $FACTORY_PROJECT_DIR support base", cmd)
	}
	if !strings.HasSuffix(cmd, "/run.sh") {
		t.Errorf("hook command = %q, want the authored script path preserved", cmd)
	}
	if strings.Contains(cmd, "${CLAUDE_PLUGIN_ROOT}") || strings.Contains(cmd, "${DROID_PLUGIN_ROOT}") {
		t.Errorf("hook command must not contain a plugin-only variable, got: %q", cmd)
	}
}
