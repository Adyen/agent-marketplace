package harnesscompile

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func mcpServerFromArtifacts(t *testing.T, result *Result, path, name string) map[string]any {
	t.Helper()
	for _, a := range result.Artifacts {
		if a.Path != path {
			continue
		}
		var document struct {
			Servers map[string]map[string]any `json:"mcpServers"`
		}
		if err := json.Unmarshal(a.Bytes, &document); err != nil {
			t.Fatalf("native JSON parser rejected %s: %v", path, err)
		}
		if server, ok := document.Servers[name]; ok {
			return server
		}
	}
	t.Fatalf("MCP server %q missing from %s: %+v", name, path, result.Artifacts)
	return nil
}

// spec: harness-compilation/factory-plugin-root-round-trips-through-mcp-servers
func TestFactoryPluginRootRoundTripsThroughMCPServers(t *testing.T) {
	src := fstest.MapFS{
		".factory-plugin/plugin.json": {Data: []byte(`{"name":"inert","version":"0.0.1"}`)},
		"mcp.json":                    {Data: []byte(`{"mcpServers":{"docs":{"command":"${DROID_PLUGIN_ROOT}/bin/server","args":["--config","${DROID_PLUGIN_ROOT}/config.json"],"env":{"DATA":"${DROID_PLUGIN_ROOT}/data"}}}}`)},
		"bin/server":                  {Data: []byte("#!/bin/sh\n")},
		"config.json":                 {Data: []byte("{}")},
		"data":                        {Data: []byte("data")},
	}
	for target, tc := range map[Target]struct{ path, token string }{
		TargetFactory: {"mcp.json", "${DROID_PLUGIN_ROOT}"},
		TargetClaude:  {".mcp.json", "${CLAUDE_PLUGIN_ROOT}"},
	} {
		t.Run(string(target), func(t *testing.T) {
			result, err := Convert(src, HarnessFactory, target)
			if err != nil {
				t.Fatal(err)
			}
			server := mcpServerFromArtifacts(t, result, tc.path, "docs")
			want := map[string]any{"command": tc.token + "/bin/server", "args": []any{"--config", tc.token + "/config.json"}, "env": map[string]any{"DATA": tc.token + "/data"}}
			if !reflect.DeepEqual(server, want) {
				t.Fatalf("server = %#v, want %#v", server, want)
			}
		})
	}
}

// spec: harness-compilation/canonical-plugin-root-compiles-to-the-factory-token
func TestCanonicalPluginRootCompilesToFactoryToken(t *testing.T) {
	src := fstest.MapFS{
		".claude-plugin/plugin.json": {Data: []byte(`{"name":"inert","version":"0.0.1"}`)},
		".mcp.json":                  {Data: []byte(`{"mcpServers":{"docs":{"command":"${CLAUDE_PLUGIN_ROOT}/bin/server","args":["--config","${CLAUDE_PLUGIN_ROOT}/config.json"],"env":{"DATA":"${CLAUDE_PLUGIN_ROOT}/data"}}}}`)},
		"bin/server":                 {Data: []byte("#!/bin/sh\n")},
		"config.json":                {Data: []byte("{}")},
		"data":                       {Data: []byte("data")},
	}
	result, err := Convert(src, HarnessClaude, TargetFactory)
	if err != nil {
		t.Fatal(err)
	}
	server := mcpServerFromArtifacts(t, result, "mcp.json", "docs")
	want := map[string]any{"command": "${DROID_PLUGIN_ROOT}/bin/server", "args": []any{"--config", "${DROID_PLUGIN_ROOT}/config.json"}, "env": map[string]any{"DATA": "${DROID_PLUGIN_ROOT}/data"}}
	if !reflect.DeepEqual(server, want) {
		t.Fatalf("server = %#v, want %#v", server, want)
	}
}

// spec: harness-compilation/gemini-project-directory-never-becomes-the-plugin-root
func TestGeminiProjectDirectoryStaysInPromptsAndBodies(t *testing.T) {
	src := fstest.MapFS{
		"commands/review.toml":       {Data: []byte("description = \"Review\"\nprompt = \"Read ${GEMINI_PROJECT_DIR}/notes.md and ${extensionPath}/guide.md\"\n")},
		".gemini/agents/reviewer.md": {Data: []byte("---\nname: reviewer\ndescription: Reviewer\nkind: local\n---\nRead ${GEMINI_PROJECT_DIR}/notes.md and ${extensionPath}/guide.md\n")},
	}
	for _, target := range []Target{TargetGemini, TargetClaude} {
		t.Run(string(target), func(t *testing.T) {
			result, err := Convert(src, HarnessGemini, target)
			if err != nil {
				t.Fatal(err)
			}
			var prompt, body bool
			for _, a := range result.Artifacts {
				text := string(a.Bytes)
				if !strings.Contains(text, "/notes.md") {
					continue
				}
				if !strings.Contains(text, "${GEMINI_PROJECT_DIR}/notes.md") {
					t.Fatalf("%s: project reference rewritten:\n%s", a.Path, text)
				}
				prompt = prompt || strings.Contains(a.Path, "review.")
				body = body || strings.Contains(a.Path, "reviewer.")
			}
			if !prompt || !body {
				t.Fatalf("prompt=%t body=%t artifacts=%+v", prompt, body, result.Artifacts)
			}
		})
	}
}
