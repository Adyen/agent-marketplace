package bundle

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"testing"
	"testing/fstest"
)

// spec: hook-resources/non-command-handler-type-loads-with-a-warning
func TestLoadHooks_HookTypeField(t *testing.T) {
	src := fstest.MapFS{
		"hooks/hooks.json": {
			Data: []byte(`{"hooks":{"PreCommit":[{"type":"http","command":"curl"}]}}`),
		},
	}
	hooks, diags, err := LoadHooks(src, "hooks/hooks.json")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(hooks) != 1 {
		t.Fatalf("expected 1 hook, got %d", len(hooks))
	}
	if hooks[0].Type != "http" {
		t.Errorf("type: got %q, want %q", hooks[0].Type, "http")
	}
	if hooks[0].Command != "curl" {
		t.Errorf("command: got %q, want %q", hooks[0].Command, "curl")
	}
	if len(diags) != 1 {
		t.Fatalf("expected 1 diagnostic, got %d", len(diags))
	}
	if diags[0].Code != diag.CodeHookClaudeUnsupportedType {
		t.Errorf("diag code: got %q, want %q", diags[0].Code, diag.CodeHookClaudeUnsupportedType)
	}
}

// spec: hook-resources/repeated-event-and-type-receive-distinct-names
func TestLoadHooks_AssignsDistinctNamesToRepeatedEventTypes(t *testing.T) {
	src := fstest.MapFS{
		"hooks/hooks.json": {
			Data: []byte(`{
				"SessionStart": [
					{ "hooks": [ { "type": "command", "command": "load-project-context" } ] },
					{ "hooks": [ { "type": "command", "command": "load-open-issues" } ] }
				]
			}`),
		},
	}

	hooks, _, err := LoadHooks(src, "hooks/hooks.json")
	if err != nil {
		t.Fatalf("LoadHooks: %v", err)
	}
	if len(hooks) != 2 {
		t.Fatalf("hook count: got %d, want 2", len(hooks))
	}

	gotNames := []string{hooks[0].Name(), hooks[1].Name()}
	wantNames := []string{"SessionStart-command", "SessionStart-command-2"}
	if gotNames[0] != wantNames[0] || gotNames[1] != wantNames[1] {
		t.Errorf("hook names: got %v, want %v", gotNames, wantNames)
	}
}
