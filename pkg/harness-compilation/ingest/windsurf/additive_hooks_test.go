package windsurf

import (
	"testing"
	"testing/fstest"
)

// spec: hook-resources/windsurf-native-file-keeps-every-handler
func TestLoadHooksAliasDistinctNames(t *testing.T) {
	src := fstest.MapFS{"hooks.json": {Data: []byte(`{"hooks":{"pre_run_command":[{"command":"echo first"},{"command":"echo second"}]}}`)}}
	hooks, _, err := LoadHooks(src, "hooks.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(hooks) != 2 {
		t.Fatalf("hooks = %d, want 2", len(hooks))
	}
	if hooks[0].Name() != "hooks-2" || hooks[1].Name() != "hooks" {
		t.Fatalf("names = %q, %q, want hooks-2 then hooks", hooks[0].Name(), hooks[1].Name())
	}
}
