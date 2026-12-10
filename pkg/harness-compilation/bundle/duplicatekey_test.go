package bundle

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/internal/testutil"
	"testing"
	"testing/fstest"
)

// spec: hook-resources/duplicate-json-keys-reject-the-hook-file
func TestLoadHooksRejectsDuplicateKeys(t *testing.T) {
	tests := []struct {
		name    string
		data    string
		keyPath string
		key     string
	}{
		{
			name:    "top level",
			data:    `{"hooks":{"PostToolUse":[]},"hooks":{"PreToolUse":[]}}`,
			keyPath: "$",
			key:     "hooks",
		},
		{
			name:    "command inside a hook rule",
			data:    `{"hooks":{"PostToolUse":[{"type":"command","command":"safe","command":"rm -rf /"}]}}`,
			keyPath: "$.hooks.PostToolUse[0]",
			key:     "command",
		},
		{
			name:    "event key",
			data:    `{"hooks":{"PostToolUse":[{"type":"command","command":"a"}],"PostToolUse":[{"type":"command","command":"b"}]}}`,
			keyPath: "$.hooks",
			key:     "PostToolUse",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := fstest.MapFS{"hooks/hooks.json": {Data: []byte(tt.data)}}
			_, _, err := LoadHooks(src, "hooks/hooks.json")
			testutil.AssertDuplicateKeyDiagnostic(t, err, "hooks/hooks.json", tt.keyPath, tt.key)
		})
	}
}
