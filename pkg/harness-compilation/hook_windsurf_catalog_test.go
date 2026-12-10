package harnesscompile

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"testing"
)

// spec: hook-resources/windsurf-refuses-explicit-timeouts
func TestWindsurfRefusesExplicitTimeouts(t *testing.T) {
	timeout := 5
	hook := ir.NewHookWithMatcherOptions("guard", "Stop", "", "echo check", "command", nil, ir.SourceRef{}, ir.WithHookTimeoutPtr(&timeout))
	result, err := Compile(hook, TargetWindsurf)
	if err != nil {
		t.Fatalf("Compile(hook, windsurf): %v", err)
	}
	if len(result.Artifacts) != 0 {
		t.Fatalf("explicit timeout must suppress the hook; artifacts = %d", len(result.Artifacts))
	}
	if !diag.HasCode(result.Diagnostics, diag.CodeHookWindsurfTimeoutUnsupported) {
		t.Fatalf("want %s diagnostic; diagnostics = %+v", diag.CodeHookWindsurfTimeoutUnsupported, result.Diagnostics)
	}
	assertHookDiagnosticsValueFree(t, result.Diagnostics, "echo check", "5")
}
