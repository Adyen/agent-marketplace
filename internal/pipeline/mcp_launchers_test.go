package pipeline

import (
	"maps"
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

const launcherEndpoint = "https://gateway.example/demo/mcp"

var testLaunchers = []config.McpLauncher{{Origin: "https://gateway.example", Command: "/opt/bin/launch"}}

func remoteServer(url string, options ...ir.McpServerOption) *ir.McpServer {
	return ir.NewMcpServerWithOptions("demo", "", nil, nil, map[string]any{"type": "http"}, ir.SourceRef{File: ".mcp.json"},
		append([]ir.McpServerOption{ir.WithMcpURL(url)}, options...)...)
}

func launch(server ir.Resource) (ir.Resource, []error) {
	resolved := []resolver.ResolvedArtifact{{Entry: catalog.Entry{Name: "demo", Kind: server.Kind(), Resource: server}}}
	warnings := applyMcpLaunchers(resolved, testLaunchers)
	return resolved[0].Resource, warnings
}

// spec: mcp-launchers/launcher-output-is-independent-of-header-order
// spec: mcp-launchers/description-and-disabled-state-are-preserved
func TestMcpLauncherProjectionIsDeterministicAndFresh(t *testing.T) {
	for _, disabled := range []bool{true, false} {
		server := remoteServer("https://GATEWAY.example:443/demo/mcp", ir.WithMcpDescription("Demo tools"), ir.WithMcpDisabled(disabled))
		server.Transport = "http"
		server.Headers = map[string]string{"b-two": "${SHARED}", "X-Three": "${THREE}", "A-One": "${SHARED}"}
		before := *server
		before.Headers, before.Extra = maps.Clone(server.Headers), maps.Clone(server.Extra)

		want := ir.NewMcpServerWithOptions("demo", "/opt/bin/launch",
			[]string{"https://GATEWAY.example:443/demo/mcp", "--header-env", "A-One=SHARED", "--header-env", "b-two=SHARED", "--header-env", "X-Three=THREE"},
			map[string]string{"SHARED": "${SHARED}", "THREE": "${THREE}"}, nil, ir.SourceRef{File: ".mcp.json"},
			ir.WithMcpDescription("Demo tools"), ir.WithMcpDisabled(disabled))
		for range 50 {
			got, warnings := launch(server)
			if len(warnings) != 0 || !reflect.DeepEqual(got, want) {
				t.Fatalf("projection = %#v, warnings = %v, want %#v", got, warnings, want)
			}
		}
		if !reflect.DeepEqual(*server, before) {
			t.Fatalf("shared server was mutated: %#v", server)
		}
	}

	plain, _ := launch(remoteServer(launcherEndpoint))
	server := plain.(*ir.McpServer)
	if server.DisabledSet || server.DescriptionSet || server.Env != nil {
		t.Fatalf("absent metadata became explicit: %#v", server)
	}
}

// spec: mcp-launchers/servers-on-other-origins-are-unchanged
func TestMcpLauncherIgnoresOtherOrigins(t *testing.T) {
	for _, url := range []string{
		"", "http://gateway.example/demo/mcp", "https://gateway.example.evil/demo/mcp", "https://gateway.example@evil.example/demo/mcp",
		"https://gateway.example:8443/demo/mcp", "https://other.example/demo/mcp", "https://${HOST}/demo/mcp", "::not a url",
	} {
		server := remoteServer(url)
		got, warnings := launch(server)
		if got != ir.Resource(server) || len(warnings) != 0 {
			t.Errorf("%q was changed: %#v, warnings = %v", url, got, warnings)
		}
	}
	if warnings := applyMcpLaunchers([]resolver.ResolvedArtifact{{Entry: catalog.Entry{Name: "demo"}}}, testLaunchers); len(warnings) != 0 {
		t.Fatalf("artifact without a resource produced warnings: %v", warnings)
	}
}

// spec: mcp-launchers/unsupported-server-configuration-stays-remote-with-a-warning
func TestMcpLauncherKeepsUnsupportedServersRemote(t *testing.T) {
	headers := func(pairs ...string) func(*ir.McpServer) {
		return func(server *ir.McpServer) {
			server.Headers = map[string]string{}
			for i := 0; i < len(pairs); i += 2 {
				server.Headers[pairs[i]] = pairs[i+1]
			}
		}
	}
	url := func(value string) func(*ir.McpServer) {
		return func(server *ir.McpServer) { server.URL = value }
	}
	cases := map[string]func(*ir.McpServer){
		"sse type":             func(s *ir.McpServer) { s.Extra = map[string]any{"type": "sse"} },
		"non-string type":      func(s *ir.McpServer) { s.Extra = map[string]any{"type": 1} },
		"sse transport":        func(s *ir.McpServer) { s.Transport = "sse" },
		"unknown field":        func(s *ir.McpServer) { s.Extra["timeout"] = "s3cret" },
		"sidecar":              func(s *ir.McpServer) { s.Ext = ext.Bag{Factory: &ext.Factory{}} },
		"command":              func(s *ir.McpServer) { s.Command = "s3cret" },
		"args":                 func(s *ir.McpServer) { s.Args = []string{"s3cret"} },
		"cwd":                  func(s *ir.McpServer) { s.Cwd = "s3cret" },
		"env":                  func(s *ir.McpServer) { s.Env = map[string]string{"KEY": "s3cret"} },
		"oauth client id":      func(s *ir.McpServer) { s.OAuthClientID = "s3cret" },
		"oauth client secret":  func(s *ir.McpServer) { s.OAuthClientSecret = "s3cret" },
		"oauth resource":       func(s *ir.McpServer) { s.OAuthResource = "s3cret" },
		"url userinfo":         url("https://user:s3cret@gateway.example/demo/mcp"),
		"url query":            url(launcherEndpoint + "?key=s3cret"),
		"url bare query":       url(launcherEndpoint + "?"),
		"url fragment":         url(launcherEndpoint + "#s3cret"),
		"url bare fragment":    url(launcherEndpoint + "#"),
		"url interpolation":    url("https://gateway.example/${s3cret}/mcp"),
		"url bare variable":    url("https://gateway.example/$s3cret/mcp"),
		"literal header":       headers("X-Key", "s3cret"),
		"embedded reference":   headers("X-Key", "s3cret ${KEY}"),
		"namespaced reference": headers("X-Key", "${env:KEY}"),
		"file reference":       headers("X-Key", "${file:s3cret}"),
		"defaulted reference":  headers("X-Key", "${KEY:-s3cret}"),
		"invalid variable":     headers("X-Key", "${1KEY}"),
		"authorization":        headers("Authorization", "${KEY}"),
		"authorization case":   headers("aUTHORIZATION", "${KEY}"),
		"duplicate header":     headers("X-Key", "${ONE}", "x-key", "${TWO}"),
		"invalid header name":  headers("X Key=", "${KEY}"),
		"option-like header":   headers("--X-Key", "${KEY}"),
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			server := remoteServer(launcherEndpoint)
			change(server)
			got, warnings := launch(server)
			if got != ir.Resource(server) || len(warnings) != 1 {
				t.Fatalf("server = %#v, warnings = %v", got, warnings)
			}
			message := warnings[0].Error()
			if !strings.Contains(message, diag.CodeMcpLauncherNotApplied) || !strings.Contains(message, "mcp/demo") {
				t.Fatalf("warning does not identify the server: %s", message)
			}
			if strings.Contains(message, "s3cret") || strings.Contains(message, "gateway.example") {
				t.Fatalf("warning contains a configured value: %s", message)
			}
		})
	}
}
