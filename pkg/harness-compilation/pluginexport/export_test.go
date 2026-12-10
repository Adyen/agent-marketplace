package pluginexport

import (
	"encoding/json"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/bundle"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/plugindecode"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func TestExportBuildsAgentPluginAndReimportsEquivalently(t *testing.T) {
	// spec: plugin-portable-format/exported-agent-plugins-package-re-imports-equivalently
	skillText := "---\nname: review\ndescription: Review code\nlicense: MIT\ncompatibility: Go projects\nmetadata:\n  team: platform\nallowed-tools: [Read, Edit]\n---\nReview the change.\n"
	files := fstest.MapFS{
		".claude-plugin/plugin.json":   &fstest.MapFile{Data: []byte(`{"name":"review-kit","description":"Code review helpers","version":"1.2.3","license":"Apache-2.0","keywords":["review","code"]}`)},
		"skills/review/SKILL.md":       &fstest.MapFile{Data: []byte(skillText)},
		"skills/review/scripts/run.sh": &fstest.MapFile{Data: []byte("#!/bin/sh\n"), Mode: 0o755},
		".mcp.json":                    &fstest.MapFile{Data: []byte(`{"mcpServers":{"local-index":{"command":"node"}}}`)},
	}
	skill := ir.NewSkillWithOptions("review", "Review code", "Review the change.\n", nil,
		map[string]any{"license": "MIT", "compatibility": "Go projects", "metadata": map[string]any{"team": "platform"}},
		ir.SourceRef{File: "skills/review/SKILL.md"},
		ir.WithSkillAllowedTools([]string{"Read", "Edit"}))
	server := ir.NewMcpServer("local-index", bundle.CanonicalRootToken+"/bin/server", []string{bundle.CanonicalRootToken + "/config"}, map[string]string{"MODE": "safe"}, nil,
		ir.SourceRef{File: ".mcp.json"})
	server.Cwd = bundle.CanonicalRootToken + "/data"
	sse := ir.NewMcpServerWithOptions("event-stream", "", nil, nil, nil, ir.SourceRef{File: ".mcp.json"},
		ir.WithMcpURL("https://example.test/events"), ir.WithMcpTransport("sse"),
		ir.WithMcpHeaders(map[string]string{"Accept": "text/event-stream"}))
	http := ir.NewMcpServerWithOptions("stream", "", nil, nil, nil, ir.SourceRef{File: ".mcp.json"},
		ir.WithMcpURL("https://example.test/mcp"), ir.WithMcpTransport("streamable-http"))
	plugin := &ir.Plugin{
		Format: "claude-plugin",
		Manifest: ir.Manifest{
			Name:        "review-kit",
			Description: "Code review helpers",
			Version:     "1.2.3",
			Extra:       map[string]any{"license": "Apache-2.0", "keywords": []any{"review", "code"}},
		},
		Members: []ir.PluginMember{{Resource: skill}, {Resource: server}, {Resource: sse}, {Resource: http}},
		Files: []ir.PluginFile{
			{Path: ".claude-plugin/plugin.json"},
			{Path: "skills/review/SKILL.md"},
			{Path: "skills/review/scripts/run.sh", Executable: true},
			{Path: ".mcp.json"},
		},
	}

	result, err := Export(plugin, files, Options{})
	if err != nil {
		t.Fatalf("Export: %v; losses=%+v", err, result.Losses)
	}
	assertFilePartition(t, plugin, result,
		map[string]map[string]bool{
			".claude-plugin/plugin.json": {"plugin.json": true},
			".mcp.json":                  {"mcp.json": true},
		},
		map[string]string{
			"skills/review/SKILL.md":       "skills/review/SKILL.md",
			"skills/review/scripts/run.sh": "skills/review/scripts/run.sh",
		}, nil)
	support := resultFileEntry(t, result, "skills/review/scripts/run.sh")
	if !support.Executable || string(support.Bytes) != "#!/bin/sh\n" {
		t.Fatalf("support file metadata = %+v", support)
	}
	var manifest map[string]any
	if err := json.Unmarshal(resultFileEntry(t, result, "plugin.json").Bytes, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest["$schema"] != pluginSchemaID || manifest["license"] != "Apache-2.0" ||
		!reflect.DeepEqual(manifest["keywords"], []any{"review", "code"}) {
		t.Fatalf("portable manifest fields = %#v", manifest)
	}
	root := t.TempDir()
	for _, file := range result.Files {
		mode := fs.FileMode(0o644)
		if file.Executable {
			mode = 0o755
		}
		name := filepath.Join(root, filepath.FromSlash(file.Path))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, file.Bytes, mode); err != nil {
			t.Fatal(err)
		}
	}
	imported, _, err := plugindecode.Decode(root, "agent-plugin")
	if err != nil {
		t.Fatalf("re-import exported package: %v", err)
	}
	if imported.Name() != plugin.Name() || imported.Manifest.Description != plugin.Manifest.Description ||
		imported.Manifest.Version != plugin.Manifest.Version || len(imported.Members) != len(plugin.Members) {
		t.Fatalf("re-imported manifest or members differ: %#v", imported)
	}
	var gotSkill *ir.Skill
	gotServers := map[string]*ir.McpServer{}
	for _, member := range imported.Members {
		switch resource := member.Resource.(type) {
		case *ir.Skill:
			gotSkill = resource
		case *ir.McpServer:
			gotServers[resource.Name()] = resource
		}
	}
	if gotSkill == nil || len(gotServers) != 3 {
		t.Fatalf("re-imported members have unexpected types: %#v", imported.Members)
	}
	if gotSkill.Name() != skill.Name() || gotSkill.Description != skill.Description || gotSkill.Body != skill.Body ||
		!reflect.DeepEqual(gotSkill.AllowedTools, skill.AllowedTools) || !reflect.DeepEqual(gotSkill.Extra, skill.Extra) {
		t.Fatalf("re-imported skill differs: %#v", gotSkill)
	}
	gotServer := gotServers[server.Name()]
	gotSSE := gotServers[sse.Name()]
	gotHTTP := gotServers[http.Name()]
	if gotServer == nil || gotSSE == nil || gotHTTP == nil {
		t.Fatalf("re-imported MCP names differ: %#v", gotServers)
	}
	if gotServer.Command != "./bin/server" || !reflect.DeepEqual(gotServer.Args, []string{"${PLUGIN_ROOT}/config"}) ||
		!reflect.DeepEqual(gotServer.Env, server.Env) || gotServer.Cwd != "${PLUGIN_ROOT}/data" ||
		gotSSE.Transport != sse.Transport || gotSSE.URL != sse.URL || !reflect.DeepEqual(gotSSE.Headers, sse.Headers) ||
		gotHTTP.Transport != http.Transport || gotHTTP.URL != http.URL {
		t.Fatalf("re-imported MCP servers differ: %#v", gotServers)
	}
	if text := string(resultFileEntry(t, result, "skills/review/SKILL.md").Bytes); !strings.Contains(text, "Review the change.") {
		t.Fatalf("skill content was not preserved: %q", text)
	}
}

func assertFilePartition(t *testing.T, plugin *ir.Plugin, result Result, consumed map[string]map[string]bool, emitted, lost map[string]string) {
	t.Helper()
	outputs := map[string]bool{}
	for _, file := range result.Files {
		if outputs[file.Path] {
			t.Fatalf("duplicate output path %q", file.Path)
		}
		outputs[file.Path] = true
	}
	for _, file := range plugin.Files {
		categories := 0
		if artifacts := consumed[file.Path]; len(artifacts) > 0 {
			categories++
			for artifact := range artifacts {
				if !outputs[artifact] {
					t.Errorf("input %q consumed into missing artifact %q", file.Path, artifact)
				}
				if file.Path != artifact && outputs[file.Path] {
					t.Errorf("consumed input %q was also emitted as a file", file.Path)
				}
			}
		}
		if output, ok := emitted[file.Path]; ok {
			categories++
			if !outputs[output] {
				t.Errorf("input %q mapped to missing output %q", file.Path, output)
			}
		}
		if loss, ok := lost[file.Path]; ok {
			categories++
			if !containsLoss(result.Losses, loss) {
				t.Errorf("input %q lacks loss %q: %+v", file.Path, loss, result.Losses)
			}
		}
		if categories != 1 {
			t.Errorf("input %q has %d accounting categories", file.Path, categories)
		}
	}
}

func containsLoss(losses []Loss, fragment string) bool {
	for _, loss := range losses {
		if strings.Contains(loss.Path, fragment) || strings.Contains(loss.Reason, fragment) {
			return true
		}
	}
	return false
}

func resultFileEntry(t *testing.T, result Result, name string) File {
	t.Helper()
	for _, file := range result.Files {
		if file.Path == name {
			return file
		}
	}
	t.Fatalf("file %q absent from export", name)
	return File{}
}
