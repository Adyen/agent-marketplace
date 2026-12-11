package bundle

import (
	_ "github.com/Adyen/agent-marketplace/pkg/harness-compilation/compile/gemini"
	"testing"
	"testing/fstest"
)

// spec: hook-resources/workspace-and-wrapped-forms-flatten-identically
func TestLoadHooksWrappedAndWorkspaceFlatRemainSupported(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
	}{
		{name: "wrapped flat", data: `{"hooks":{"PostToolUse":[{"type":"command","command":"echo wrapped"}]}}`},
		{name: "workspace flat", data: `{"PostToolUse":[{"type":"command","command":"echo workspace"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hooks, _, err := LoadHooks(fstest.MapFS{"hooks.json": {Data: []byte(tc.data)}}, "hooks.json")
			if err != nil || len(hooks) != 1 || hooks[0].Command == "" {
				t.Fatalf("hooks = %#v err=%v", hooks, err)
			}
		})
	}
}
