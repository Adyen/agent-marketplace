package gemini_test

import (
	"encoding/json"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	_ "github.com/Adyen/agent-marketplace/pkg/harness-compilation/compile/claude"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ingest/gemini"
	"testing"
	"testing/fstest"
)

// Native hook ingestion keeps the Gemini event name and records provenance;
// the catalog resolver translates it at compile time.
// spec: hook-resources/gemini-beforeagent-maps-to-userpromptsubmit
func TestLoadHooksKeepsNativeBeforeAgentEvent(t *testing.T) {
	src := fstest.MapFS{
		".gemini/settings.json": &fstest.MapFile{
			Data: []byte(`{
  "hooks": {
    "BeforeAgent": [
      {
        "type": "command",
        "command": "echo hi"
      }
    ]
  }
}`),
		},
	}

	hooks, diags, err := gemini.LoadHooks(src, ".gemini/settings.json")
	if err != nil {
		t.Fatalf("LoadHooks: %v", err)
	}
	if len(hooks) != 1 {
		t.Fatalf("hooks = %d, want 1", len(hooks))
	}
	if hooks[0].Event != "BeforeAgent" || hooks[0].HookSource != "gemini" {
		t.Fatalf("Event = %q HookSource = %q, want native BeforeAgent/gemini provenance", hooks[0].Event, hooks[0].HookSource)
	}
	if len(diags) != 0 {
		t.Fatalf("diagnostics = %#v, want none for a documented BeforeAgent event", diags)
	}

	result, err := hcc.Compile(hooks[0], hcc.TargetClaude)
	if err != nil {
		t.Fatalf("Compile for Claude Code: %v", err)
	}
	if diag.HasErrors(result.Diagnostics) {
		t.Fatalf("compile diagnostics = %#v", result.Diagnostics)
	}
	matched := false
	for _, art := range result.Artifacts {
		if !art.Fragment {
			continue
		}
		var emitted struct {
			Hooks map[string][]map[string]any `json:"hooks"`
		}
		if err := json.Unmarshal(art.Bytes, &emitted); err != nil {
			t.Fatalf("decode Claude hooks fragment %s: %v", art.Path, err)
		}
		for event, entries := range emitted.Hooks {
			if event != "UserPromptSubmit" {
				t.Fatalf("compiled Claude hook event = %q, want UserPromptSubmit", event)
			}
			for _, entry := range entries {
				if entry["type"] == "command" && entry["command"] == "echo hi" {
					matched = true
				}
			}
		}
	}
	if !matched {
		t.Fatalf("compiled Claude artifacts = %+v, want UserPromptSubmit command hook echo hi", result.Artifacts)
	}
}
