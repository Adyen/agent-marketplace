package codex

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"testing"
	"testing/fstest"
)

// spec: hook-resources/unsupported-codex-handlers-are-skipped
func TestUnsupportedHooksAreSuppressedDuringIngestion(t *testing.T) {
	src := fstest.MapFS{
		".codex/hooks.json": {Data: []byte(`{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"./valid"},{"type":"prompt","command":"ignored"},{"type":"mcp_tool","server":"future","tool":"unreleased"}]}],"Notification":[{"hooks":[{"type":"command","command":"./inert"}]}]}}`)},
	}
	bundle, err := LoadBundle(src)
	if err != nil {
		t.Fatal(err)
	}
	// Unsupported handler types are still skipped at ingestion; the
	// undeclared Notification event is preserved verbatim with a warning
	// instead of being dropped, and the resolver refuses it cross-harness.
	if len(bundle.Resources) != 2 {
		t.Fatalf("resources = %#v, want the command hook plus the preserved Notification hook", bundle.Resources)
	}
	for _, r := range bundle.Resources {
		if r.Kind() != ir.KindHook {
			t.Fatalf("resource = %#v, want only hooks", r)
		}
	}
	for _, code := range []string{diag.CodeIngestCodexHookUnsupported, diag.CodeIngestCodexHookEventUnmappable} {
		if !hasDiagnosticCode(bundle.Diagnostics, code) {
			t.Fatalf("diagnostics = %#v, want %q", bundle.Diagnostics, code)
		}
	}
}

func hasDiagnosticCode(diagnostics []diag.Diagnostic, code string) bool {
	for _, diagnostic := range diagnostics {
		if diagnostic.Code == code {
			return true
		}
	}
	return false
}
