package opencode

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/compile"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/internal/yamlfm"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	ext "github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir/ext"
	"strings"
	"testing"
)

func frontmatterField(t *testing.T, artifact []byte) map[string]any {
	t.Helper()
	fm, _, err := yamlfm.ParseYAMLFrontmatter(strings.NewReader(string(artifact)))
	if err != nil {
		t.Fatal(err)
	}
	return fm
}

// spec: harness-opencode/an-unmappable-canonical-model-is-not-emitted
func TestUnmappableCanonicalModelIsNotEmitted(t *testing.T) {
	for _, resource := range []ir.Resource{
		ir.NewCommand("check", "Check", "Body", map[string]any{"model": "haiku"}, ir.SourceRef{}),
		ir.NewCommand("check", "Check", "Body", map[string]any{"model": "claude-haiku-3-5-20241022"}, ir.SourceRef{}),
		ir.NewSubagent("reviewer", "Review", "Body", "gemini-3-flash-preview", nil, "", nil, "", nil, ir.SourceRef{}),
		ir.NewSubagent("reviewer", "Review", "Body", "gemini-3-preview", nil, "", nil, "", nil, ir.SourceRef{}),
	} {
		result, err := compile.Compile(resource, "opencode")
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Artifacts) != 1 {
			t.Fatalf("model loss must retain the resource: %#v", result)
		}
		if strings.Contains(string(result.Artifacts[0].Bytes), "model:") {
			t.Fatalf("unmappable canonical model was emitted: %s", result.Artifacts[0].Bytes)
		}
		if diag.HasErrors(result.Diagnostics) || !diag.HasCode(result.Diagnostics, diag.CodeModelUnresolved) {
			t.Fatalf("model loss was not reported as a stable warning: %#v", result.Diagnostics)
		}
	}

	// Verified native identifiers and explicit model overrides stay intact.
	nativeCommand := ir.NewCommand("check", "Check", "Body", map[string]any{"model": "haiku"}, ir.SourceRef{})
	nativeCommand.Ext.OpenCode = &ext.OpenCode{Model: "provider/native"}
	for _, tc := range []struct {
		name     string
		resource ir.Resource
		options  []compile.Option
		want     string
	}{
		{"mapped canonical model", ir.NewSubagent("reviewer", "Review", "Body", "sonnet", nil, "", nil, "", nil, ir.SourceRef{}), nil, "anthropic/claude-sonnet-4-5-20250929"},
		{"native model", nativeCommand, nil, "provider/native"},
		{"override", ir.NewSubagent("reviewer", "Review", "Body", "haiku", nil, "", nil, "", nil, ir.SourceRef{}), []compile.Option{compile.WithModelOverride(map[string]string{"haiku": "provider/custom"})}, "provider/custom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := compile.Compile(tc.resource, "opencode", tc.options...)
			if err != nil || len(result.Artifacts) != 1 || diag.HasErrors(result.Diagnostics) {
				t.Fatalf("compile: %v %#v", err, result)
			}
			fm := frontmatterField(t, result.Artifacts[0].Bytes)
			if fm["model"] != tc.want {
				t.Fatalf("model=%v, want %q", fm["model"], tc.want)
			}
		})
	}
}
