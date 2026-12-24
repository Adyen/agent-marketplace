package config

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

const v4Header = "apiVersion: agent-marketplace/v4\n"
const transportRule = `mcp_transport_overrides:
  - match: {transport: http, origin: 'https://gateway.example', path: '/{server}/mcp'}
    use: {transport: stdio, command: workspace-mcp, args: ['{server}']}
`

// spec: config-layering/writable-layers-cannot-supply-mcp-transport-rules
func TestMCPTransportAuthority(t *testing.T) {
	for _, source := range []Source{Organization, UserPersonal, RepoCommitted, RepoPersonal} {
		t.Run(source.String(), func(t *testing.T) {
			root := newV4OnlyFixture(t).paths[source]
			fragment := filepath.Join(filepath.Dir(root), "transport.yaml")
			writeFile(t, fragment, transportRule)
			for _, body := range []string{transportRule, "include: transport.yaml\n"} {
				writeFile(t, root, v4Header+body)
				_, err := LoadV4ConfigIfPresent(root, source)
				if source == Organization {
					if err != nil {
						t.Fatal(err)
					}
					continue
				}
				var validation *V4ValidationError
				if !errors.As(err, &validation) || validation.Code != "v4.layer-field" || validation.Path != "mcp_transport_overrides" {
					t.Fatalf("expected organization-only field refusal, got %v", err)
				}
			}
		})
	}
}

// spec: config-layering/invalid-mcp-transport-rule
func TestInvalidMCPTransportRule(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"credentials", "gateway.example", "user@gateway.example"},
		{"origin path", "gateway.example", "gateway.example/path"},
		{"insecure", "https://", "http://"},
		{"empty port", "gateway.example", "gateway.example:"},
		{"invalid port", "gateway.example", "gateway.example:65536"},
		{"interpolated host", "gateway.example", "$HOST"},
		{"invalid literal", "gateway.example", "[gateway.example]"},
		{"embedded segment", "/{server}", "/prefix-{server}"},
		{"second capture", "/mcp", "/{server}"},
		{"source", "transport: http", "transport: sse"},
		{"destination", "transport: stdio", "transport: http"},
		{"command substitution", "workspace-mcp", "'{server}'"},
		{"command with arguments", "workspace-mcp", "'workspace-mcp --verbose'"},
		{"path substitution", "workspace-mcp", "'/Applications/Workspace MCP/{server}'"},
		{"path control character", "workspace-mcp", `"/opt/bin/workspace\tmcp"`},
		{"non-string command", "workspace-mcp", "true"},
		{"embedded argument", "['{server}']", "['--name={server}']"},
		{"duplicate argument", "['{server}']", "['{server}', '{server}']"},
		{"non-string argument", "['{server}']", "[42, '{server}']"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.Replace(transportRule, tc.from, tc.to, 1)
			_, err := ParseV4([]byte(v4Header + body))
			var validation *V4ValidationError
			if !errors.As(err, &validation) || validation.Code != "v4.mcp-transport" {
				t.Fatalf("expected invalid transport rule, got %v", err)
			}
		})
	}
}

// spec: config-layering/included-transport-rules-take-precedence
func TestMCPTransportIncludes(t *testing.T) {
	const helper = "/Applications/Workspace MCP/bin/helper"
	root := newV4OnlyFixture(t).paths[Organization]
	included := strings.Replace(transportRule, "workspace-mcp", `"`+helper+`"`, 1)
	writeFile(t, filepath.Join(filepath.Dir(root), "routes.yaml"), included)
	writeFile(t, root, v4Header+"include: routes.yaml\n"+transportRule)
	cfg, err := LoadV4ConfigIfPresent(root, Organization)
	if err != nil {
		t.Fatal(err)
	}
	cmd, _, ok := MCPStdioFor(cfg.MCPTransportRules, "https://gateway.example/code/mcp")
	if !ok || cmd != helper {
		t.Fatalf("expected the included rule first, got %q", cmd)
	}
}

// spec: config-layering/transport-rules-compare-https-origins-and-literal-paths
func TestMCPTransportEndpoint(t *testing.T) {
	cfg, err := ParseV4([]byte(v4Header + transportRule))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ endpoint, want string }{
		{"https://gateway.example/code_graph/mcp", "code_graph"},
		{"HTTPS://GATEWAY.EXAMPLE:0443/X-1/mcp/", "X-1"},
		{"https://gateway.example:443/code/mcp", "code"},
		{"https://gateway.example:8443/code/mcp", ""},
		{"https://gateway.example.other/code/mcp", ""},
		{"https://gateway.example:/code/mcp", ""},
		{"https://user@gateway.example/code/mcp", ""},
		{"https://gateway.example/code/mcp?", ""},
		{"https://gateway.example/code/mcp#fragment", ""},
		{"https://gateway.example/code/mcp?variant=two", ""},
		{"https://gateway.example/code/extra/mcp", ""},
		{"https://gateway.example/--help/mcp", ""},
		{"https://gateway.example/a%2fb/mcp", ""},
		{"https://gateway.example/%61/mcp", ""},
	} {
		command, args, matched := MCPStdioFor(cfg.MCPTransportRules, tc.endpoint)
		if matched != (tc.want != "") || matched && (command != "workspace-mcp" || len(args) != 1 || args[0] != tc.want) {
			t.Errorf("%s: got (%q, %q, %t), want identifier %q", tc.endpoint, command, args, matched, tc.want)
		}
	}
}
