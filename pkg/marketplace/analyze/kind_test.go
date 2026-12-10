package analyze

import (
	"context"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"testing"
)

// spec: hook-resources/hook-resource-yields-the-capability-finding
func TestHookAnalyzer(t *testing.T) {
	h := ir.NewHook("pre-tool", "PreToolUse", "echo", "command", nil, ir.SourceRef{})
	a := hookAnalyzer{}
	report, err := a.Analyze(context.Background(), h, nil, DefaultOptions())
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	hasHook := false
	for _, f := range report.Findings {
		if f.Code == FindingHookCapability {
			hasHook = true
		}
	}
	if !hasHook {
		t.Fatal("expected hook capability finding")
	}
}
