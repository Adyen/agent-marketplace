package windsurf

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"testing"
)

// spec: hook-resources/windsurf-splits-pretooluse-by-translated-tool-matcher
func TestTranslateHook_PreToolUse_EmptyMatcher(t *testing.T) {
	translator := Compiler{}
	hook := ir.NewHook(
		"PreToolUse-command",
		"PreToolUse",
		"scripts/check-all.sh",
		"command",
		nil,
		ir.SourceRef{File: "hooks/hooks.json", Line: 0},
	)

	artifacts, diags, err := translator.Translate(hook)
	if err != nil {
		t.Fatalf("Translate(hook): %v", err)
	}
	if len(artifacts) != 0 {
		t.Fatalf("Translate(hook) artifacts = %d, want 0 (unmappable)", len(artifacts))
	}
	if len(diags) != 1 {
		t.Fatalf("Translate(hook) diags = %d, want 1", len(diags))
	}
	if diags[0].Code != diag.CodeHookWindsurfEventUnmappable {
		t.Fatalf("diag code = %q, want %q", diags[0].Code, diag.CodeHookWindsurfEventUnmappable)
	}
}
