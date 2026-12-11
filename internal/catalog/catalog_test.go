package catalog

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

// spec: resource-prerequisites/command-and-subagent-prerequisites
func TestLoadCommandAndSubagentPrerequisites(t *testing.T) {
	mapFS := fstest.MapFS{
		"commands/deploy.md": &fstest.MapFile{
			Data: []byte("---\nname: deploy\ndescription: Deploy command\nmetadata:\n  requires:\n    - kind: mcp\n      name: deploy-server\n      registry: git@example.com:mcp.git\n---\nRun deploy\n"),
		},
		"agents/reviewer.md": &fstest.MapFile{
			Data: []byte("---\nname: reviewer\ndescription: Reviews code\nmetadata:\n  requires:\n    - helper-skill\n    - mcp:lint-server\n---\nYou are a reviewer\n"),
		},
	}

	cat, err := LoadFS(mapFS, "claude")
	if err != nil {
		t.Fatalf("LoadFS = _, %v", err)
	}

	want := map[string][]Requirement{
		"deploy": {
			{Kind: ir.KindMcpServer, Name: "deploy-server", Registry: "git@example.com:mcp.git"},
		},
		"reviewer": {
			{Kind: ir.KindSkill, Name: "helper-skill"},
			{Kind: ir.KindMcpServer, Name: "lint-server"},
		},
	}
	var found int
	for _, e := range cat.Entries {
		wantReqs, ok := want[e.Name]
		if !ok {
			continue
		}
		found++
		got := RequirementsFromResource(e.Resource)
		if !reflect.DeepEqual(got, wantReqs) {
			t.Errorf("%s requirements = %#v, want %#v", e.Name, got, wantReqs)
		}
	}
	if found != len(want) {
		t.Fatalf("found %d entries with declared requires, want %d; entries=%#v", found, len(want), cat.Entries)
	}
}

// spec: resource-prerequisites/structured-mcp-prerequisite
// spec: resource-prerequisites/shorthand-prerequisite
// spec: resource-prerequisites/structured-item-without-kind
// spec: resource-prerequisites/kind-alias-spellings
// spec: resource-prerequisites/kind-all-is-rejected
// spec: resource-prerequisites/shorthand-without-a-kind
// spec: resource-prerequisites/surrounding-whitespace-is-trimmed
func TestRequirementsFromExtra(t *testing.T) {
	tests := []struct {
		name  string
		extra map[string]any
		want  []Requirement
	}{
		{
			name: "nil metadata",
		},
		{
			name: "structured MCP with provider hints",
			extra: map[string]any{"metadata": map[string]any{"requires": []any{
				map[string]any{"kind": "mcp", "name": "genai-atlassian", "registry": "git@example.com:mcp.git", "path": "servers"},
			}}},
			want: []Requirement{{Kind: ir.KindMcpServer, Name: "genai-atlassian", Registry: "git@example.com:mcp.git", Path: "servers"}},
		},
		{
			name: "MCP and skill requirements",
			extra: map[string]any{
				"metadata": map[string]any{
					"requires": []any{
						"mcp:genai-atlassian",
						map[string]any{
							"name":     "supporting-skill",
							"registry": "git@example.com:skills.git",
							"path":     "plugins/support",
						},
						"unknown:ignored",
					},
				},
			},
			want: []Requirement{
				{Kind: ir.KindMcpServer, Name: "genai-atlassian"},
				{
					Kind:     ir.KindSkill,
					Name:     "supporting-skill",
					Registry: "git@example.com:skills.git",
					Path:     "plugins/support",
				},
			},
		},
		{
			name: "missing and empty kind default to skill",
			extra: map[string]any{"metadata": map[string]any{"requires": []any{
				map[string]any{"name": "supporting-skill"},
				map[string]any{"kind": "", "name": "other-skill"},
			}}},
			want: []Requirement{
				{Kind: ir.KindSkill, Name: "supporting-skill"},
				{Kind: ir.KindSkill, Name: "other-skill"},
			},
		},
		{
			name: "kind alias spellings",
			extra: map[string]any{"metadata": map[string]any{"requires": []any{
				map[string]any{"kind": "MCP_Servers", "name": "docs-server"},
				map[string]any{"kind": "agents", "name": "helper-agent"},
				map[string]any{"kind": "Commands", "name": "run-tests"},
			}}},
			want: []Requirement{
				{Kind: ir.KindMcpServer, Name: "docs-server"},
				{Kind: ir.KindSubagent, Name: "helper-agent"},
				{Kind: ir.KindCommand, Name: "run-tests"},
			},
		},
		{
			name: "kind all rejected while sibling retained",
			extra: map[string]any{"metadata": map[string]any{"requires": []any{
				map[string]any{"kind": "all", "name": "supporting-skill"},
				" ALL :everything",
				"all : spaced",
				map[string]any{"kind": "skill", "name": "kept-skill"},
			}}},
			want: []Requirement{{Kind: ir.KindSkill, Name: "kept-skill"}},
		},
		{
			name: "bare string shorthand defaults to skill",
			extra: map[string]any{"metadata": map[string]any{"requires": []any{
				"other-skill",
			}}},
			want: []Requirement{{Kind: ir.KindSkill, Name: "other-skill"}},
		},
		{
			name: "surrounding whitespace is trimmed",
			extra: map[string]any{"metadata": map[string]any{"requires": []any{
				" mcp : docs-server ",
				map[string]any{
					"kind":     " mcp ",
					"name":     " genai-atlassian ",
					"registry": " git@example.com:mcp.git ",
					"path":     " servers ",
				},
			}}},
			want: []Requirement{
				{Kind: ir.KindMcpServer, Name: "docs-server"},
				{
					Kind:     ir.KindMcpServer,
					Name:     "genai-atlassian",
					Registry: "git@example.com:mcp.git",
					Path:     "servers",
				},
			},
		},
		{
			name: "collection rejected",
			extra: map[string]any{"metadata": map[string]any{"requires": []any{
				"collection:team-bundle",
			}}},
			want: []Requirement{},
		},
		{
			name:  "non-list requires ignored",
			extra: map[string]any{"metadata": map[string]any{"requires": "mcp:genai-atlassian"}},
		},
		{
			name: "blank names skipped",
			extra: map[string]any{"metadata": map[string]any{"requires": []any{
				"mcp: ",
				map[string]any{"kind": "mcp", "name": " "},
			}}},
			want: []Requirement{},
		},
		{
			name: "invalid items among valid items",
			extra: map[string]any{"metadata": map[string]any{"requires": []any{
				"mcp:docs-server",
				map[string]any{"kind": "weird", "name": "unknown-kind"},
				"collection:team-bundle",
				map[string]any{"kind": "skill"},
				42,
				map[string]any{"name": "kept-skill"},
			}}},
			want: []Requirement{
				{Kind: ir.KindMcpServer, Name: "docs-server"},
				{Kind: ir.KindSkill, Name: "kept-skill"},
			},
		},
		{
			name: "non-string map values skipped",
			extra: map[string]any{"metadata": map[string]any{"requires": []any{
				map[string]any{"kind": 42, "name": "wrong-kind"},
				map[string]any{"kind": "mcp", "name": 42},
				map[string]any{"kind": "mcp", "name": "wrong-registry", "registry": 42},
			}}},
			want: []Requirement{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := requirementsFromExtra(tt.extra)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("requirementsFromExtra() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

// spec: harness-opencode/container-registries-keep-their-bundles-beside-an-opencode-folder
func TestDiscoverKeepsContainerBundlesBesideOpenCode(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"team/.claude-plugin/plugin.json":  `{"name":"team"}`,
		"team/skills/review/SKILL.md":      "---\nname: review\ndescription: Review\n---\nBody\n",
		".opencode/commands/local-tool.md": "Maintainer OpenCode command\n",
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := Discover(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Entries) != 1 || loaded.Entries[0].Name != "review" || loaded.Entries[0].SourceHarness != "claude" {
		t.Fatalf("container entries = %#v, want only the team bundle's skill", loaded.Entries)
	}
	reported := false
	for _, m := range loaded.Malformed {
		reported = reported || (m.DirName == diag.CodeIngestAutodetectAmbiguous && strings.Contains(m.Error.Error(), "opencode"))
	}
	if !reported {
		t.Fatalf("unread OpenCode folder was not reported: %#v", loaded.Malformed)
	}
	explicit, err := Discover(dir, "opencode")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range explicit.Entries {
		found = found || (entry.Name == "local-tool" && entry.SourceHarness == "opencode")
	}
	if !found {
		t.Fatalf("explicit opencode did not read the root: %#v", explicit.Entries)
	}
}
