package artifact

import (
	"encoding/json"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"testing"
)

// spec: marketplace-api/canonical-null-extra-is-not-a-native-extension
func TestCanonicalHookMetadataProjectionCompatibility(t *testing.T) {
	hook := ir.NewHook("guard", "PreToolUse", "echo safe", "command", nil, ir.SourceRef{})
	resource, err := DecodeResource("hook", earlierNullExtraPayload(t, hook))
	if err != nil {
		t.Fatal(err)
	}
	if value, retained := resource.(*ir.Hook).Extra["Extra"]; !retained || value != nil {
		t.Fatalf("canonical hook metadata changed: %#v", resource.(*ir.Hook).Extra)
	}
}

// earlierNullExtraPayload returns r's payload as encoders before #724 wrote it,
// with the serializer's null Extra member.
func earlierNullExtraPayload(t *testing.T, r ir.Resource) []byte {
	t.Helper()
	canonical, err := FromIR(r)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(canonical.Payload, &fields); err != nil {
		t.Fatal(err)
	}
	fields["Extra"] = nil
	payload, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

// spec: marketplace-api/non-hook-canonical-metadata-compatibility
func TestCanonicalNonHookNullExtraCompatibility(t *testing.T) {
	for _, kind := range []string{"skill", "command", "subagent", "mcpserver"} {
		t.Run(kind, func(t *testing.T) {
			resource, err := DecodeResource(kind, []byte(`{"name":"resource","Extra":null}`))
			if err != nil {
				t.Fatal(err)
			}
			extra, err := extractExtra(resource)
			if err != nil {
				t.Fatal(err)
			}
			if value, retained := extra["Extra"]; !retained || value != nil {
				t.Fatalf("non-hook canonical metadata changed: %#v", extra)
			}
		})
	}
}
