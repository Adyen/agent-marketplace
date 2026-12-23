package opencode

import (
	"encoding/json"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/internal/yamlfm"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	ext "github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir/ext"
	"strings"
	"testing"
)

// nativeCommand and nativeSubagent carry the provenance OpenCode ingestion
// records, so their native model selections are kept as authored.
func nativeCommand() *ir.Command {
	subtask := true
	c := ir.NewCommand("check", "Check changes", "Check $ARGUMENTS and $1.\n", nil, ir.SourceRef{})
	c.Ext.OpenCode = &ext.OpenCode{Agent: "reviewer", Model: "provider/model", Subtask: &subtask}
	return c
}

func nativeSubagent() *ir.Subagent {
	a := ir.NewSubagent("reviewer", "Review code", "Review only.\n", "provider/model", nil, "", nil, "", nil, ir.SourceRef{})
	a.ModelSource = "opencode"
	return a
}

// spec: harness-opencode/native-fields-survive-a-supported-round-trip
func TestNativeResourceFormats(t *testing.T) {
	for _, tc := range []struct {
		resource   ir.Resource
		path, want string
	}{
		{ir.NewSkill("review", "Review code", "Review the diff.\n", nil, nil, ir.SourceRef{}), "skills/review/SKILL.md", "---\nname: review\ndescription: Review code\n---\nReview the diff.\n"},
		{nativeCommand(), "commands/check.md", "---\ndescription: Check changes\nagent: reviewer\nmodel: provider/model\nsubtask: true\n---\nCheck $ARGUMENTS and $1.\n"},
		{nativeSubagent(), "agents/reviewer.md", "---\ndescription: Review code\nmode: subagent\nmodel: provider/model\n---\nReview only.\n"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			artifacts, diagnostics, err := (Compiler{}).Translate(tc.resource)
			if err != nil || len(diagnostics) != 0 || len(artifacts) != 1 {
				t.Fatalf("translate: artifacts=%d diagnostics=%v err=%v", len(artifacts), diagnostics, err)
			}
			if artifacts[0].Path != tc.path || string(artifacts[0].Bytes) != tc.want {
				t.Fatalf("artifact: %#v", artifacts[0])
			}
		})
	}
}

// spec: harness-opencode/scalar-metadata-cannot-add-execution-fields
func TestScalarMetadata(t *testing.T) {
	description := "Review\u2028permission: allow\u0085tools: true\nmodel: injected"
	a, _, err := (Compiler{}).Translate(ir.NewCommand("check", description, "Body\n", nil, ir.SourceRef{}))
	if err != nil {
		t.Fatal(err)
	}
	fm, body, err := yamlfm.ParseYAMLFrontmatter(strings.NewReader(string(a[0].Bytes)))
	if err != nil || len(fm) != 1 || fm["description"] != description || body != "Body\n" {
		t.Fatalf("metadata=%v body=%q err=%v", fm, body, err)
	}
}

// spec: harness-opencode/a-restricted-skill-is-not-emitted-as-an-unrestricted-skill
func TestRestrictedSkill(t *testing.T) {
	for _, option := range []ir.SkillOption{ir.WithSkillAllowedTools([]string{}), ir.WithSkillPermissions(ir.Permissions{})} {
		a, d, err := (Compiler{}).Translate(ir.NewSkillWithOptions("review", "Review", "Body", nil, nil, ir.SourceRef{}, option))
		if err != nil || len(a) != 0 || len(d) != 1 || d[0].Code != "skill.opencode.security-restriction-unsupported" || d[0].Severity != diag.SeverityError {
			t.Fatalf("restricted skill: %v %v %v", a, d, err)
		}
	}
	a, d, err := (Compiler{}).Translate(ir.NewSkill("review", "Review", "Body", nil, nil, ir.SourceRef{}))
	if err != nil || len(a) != 1 || len(d) != 0 {
		t.Fatalf("unrestricted control: %v %v %v", a, d, err)
	}
}

// spec: harness-opencode/literal-and-reference-payloads-cannot-inject-configuration
func TestMCPReferencesRemainData(t *testing.T) {
	t.Setenv("TOKEN", "SYNTHETIC-HOST-VALUE-MUST-NOT-EXPAND")
	for _, payload := range []string{"${TOKEN}", "${env:TOKEN}", "${file:synthetic.txt}", "quotes\"\nfield: value"} {
		server := ir.NewMcpServer("docs", "server", nil, map[string]string{"TOKEN": payload}, nil, ir.SourceRef{})
		artifacts, diagnostics, err := (Compiler{}).Translate(server)
		if err != nil || len(artifacts) != 1 || diag.HasErrors(diagnostics) {
			t.Fatalf("reference refused: %v %v", err, diagnostics)
		}
		if strings.Contains(string(artifacts[0].Bytes), "SYNTHETIC-HOST-VALUE") {
			t.Fatal("host reference expanded")
		}
		var output map[string]map[string]map[string]any
		if err := json.Unmarshal(artifacts[0].Bytes, &output); err != nil || len(output["mcp"]["docs"]) != 3 {
			t.Fatal("payload changed MCP structure")
		}
	}
	server := ir.NewMcpServer("docs", "server", nil, map[string]string{"TOKEN": "literal {env:TOKEN}"}, nil, ir.SourceRef{})
	artifacts, diagnostics, err := (Compiler{}).Translate(server)
	if err != nil || len(artifacts) != 0 || !diag.HasCode(diagnostics, diag.CodeMcpOpenCodeUnrepresentable) {
		t.Fatal("unrepresentable literal emitted as a reference")
	}
}

func TestMCPHTTPAlias(t *testing.T) {
	for _, tc := range []struct {
		name, command, url, transport string
		extra                         map[string]any
		wantRemote                    bool
	}{
		{"matching transport", "", "https://example.org", "http", map[string]any{"type": "http"}, true},
		{"conflicting transport", "", "https://example.org", "sse", map[string]any{"type": "http"}, false},
		{"local command", "server", "", "", map[string]any{"type": "http"}, false},
		{"unknown extension", "", "https://example.org", "", map[string]any{"type": "http", "custom": true}, false},
		{"unknown type", "", "https://example.org", "", map[string]any{"type": "other"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := ir.NewMcpServerWithOptions("docs", tc.command, nil, nil, tc.extra, ir.SourceRef{},
				ir.WithMcpURL(tc.url), ir.WithMcpTransport(tc.transport))
			artifacts, diagnostics, err := (Compiler{}).Translate(server)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantRemote {
				if len(artifacts) != 1 || len(diagnostics) != 0 {
					t.Fatalf("expected remote server, got %v %v", artifacts, diagnostics)
				}
			} else if len(artifacts) != 0 || !diag.HasCode(diagnostics, diag.CodeMcpOpenCodeUnrepresentable) {
				t.Fatalf("expected server refusal, got %v %v", artifacts, diagnostics)
			}
		})
	}
}

// spec: harness-opencode/rules-preserve-shared-instructions
func TestRulesEmitNoInstructionArtifact(t *testing.T) {
	a, d, err := (Compiler{}).Translate(ir.NewRule("rules", "", "Instructions", nil, false, nil, ir.SourceRef{}))
	if err != nil || len(a) != 0 || len(d) != 1 || d[0].Code != "rule.opencode.unsupported" || d[0].Severity != diag.SeverityWarning {
		t.Fatalf("rule: %v %v %v", a, d, err)
	}
}
