package pipeline

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir/ext"
)

const transportConfig = `apiVersion: agent-marketplace/v4
mcp_transport_overrides:
  - match: {transport: http, origin: https://gateway.example, path: '/tools/{server}/mcp'}
    use: {transport: stdio, command: bridge, args: [connect, '{server}']}
`

// spec: resource-selection/only-plain-machine-http-connections-are-eligible
func TestMCPTransportEligibility(t *testing.T) {
	cfg, err := config.ParseV4([]byte(transportConfig))
	if err != nil {
		t.Fatal(err)
	}
	const endpoint = "https://gateway.example/tools/code_graph/mcp/"
	for _, tc := range []struct {
		name   string
		source config.Source
		change ir.McpServerOption
		apply  bool
		warn   bool
	}{
		{"organization", config.Organization, nil, true, false},
		{"user", config.UserPersonal, nil, true, false},
		{"project", config.RepoCommitted, nil, false, false},
		{"local", config.RepoPersonal, nil, false, false},
		{"unset", config.SourceUnset, nil, false, false},
		{"disabled", config.UserPersonal, ir.WithMcpDisabled(true), false, false},
		{"unrelated", config.UserPersonal, ir.WithMcpURL("https://gateway.example/v2/code_graph/mcp"), false, false},
		{"implicit", config.UserPersonal, ir.WithMcpTransport(""), false, true},
		{"sse", config.UserPersonal, ir.WithMcpTransport("sse"), false, true},
		{"conflict", config.UserPersonal, func(s *ir.McpServer) { s.Extra = map[string]any{"type": "sse"} }, false, true},
		{"oauth", config.UserPersonal, ir.WithMcpOAuth("client", "private-value", ""), false, true},
		{"headers", config.UserPersonal, ir.WithMcpHeaders(map[string]string{"X-Project": "private-value"}), false, true},
		{"process", config.UserPersonal, func(s *ir.McpServer) { s.Env = map[string]string{"KEY": "private-value"} }, false, true},
		{"extra", config.UserPersonal, func(s *ir.McpServer) { s.Extra = map[string]any{"timeout": 10} }, false, true},
		{"sidecar", config.UserPersonal, func(s *ir.McpServer) { s.Ext = ext.Bag{Factory: &ext.Factory{}} }, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := ir.SourceRef{File: ".mcp.json"}
			server := ir.NewMcpServerWithOptions("search", "", nil, nil, nil, source,
				ir.WithMcpDescription("Search"), ir.WithMcpDisabled(false), ir.WithMcpURL(endpoint), ir.WithMcpTransport("http"), tc.change)
			before := *server
			resolved := []resolver.ResolvedArtifact{{Source: tc.source, Entry: catalog.Entry{Name: "search", Resource: server}}}
			warnings := applyMCPTransportOverrides(resolved, cfg.MCPTransportRules)
			want := &before
			if tc.apply {
				want = ir.NewMcpServerWithOptions("search", "bridge", []string{"connect", "code_graph"}, nil, nil, source,
					ir.WithMcpDescription("Search"), ir.WithMcpDisabled(false))
			}
			if !reflect.DeepEqual(resolved[0].Resource, want) || !reflect.DeepEqual(*server, before) {
				t.Fatalf("resolved = %#v, want %#v; catalog = %#v", resolved[0].Resource, want, server)
			}
			if !tc.warn && len(warnings) != 0 || tc.warn && len(warnings) != 1 {
				t.Fatalf("unexpected warnings: %v", warnings)
			}
			if tc.warn {
				issue := warnings[0].(*diagIssue)
				if issue.DiagnosticCode() != "mcp.transport-not-applied" || issue.DiagnosticSeverity() != diag.SeverityWarning ||
					issue.Resource() != "mcp/search" || strings.Contains(issue.Error(), "private-value") || strings.Contains(issue.Error(), "gateway.example") {
					t.Fatalf("unexpected diagnostic: %v", issue)
				}
			}
		})
	}
}
