package tui

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	ansi "github.com/charmbracelet/x/ansi"
	"strings"
	"testing"
)

// spec: tui-rendering/distinct-non-digest-revision-stays-visible
func TestRenderDetailPreservesHumanRevisionAndMalformedDigest(t *testing.T) {
	tests := []struct {
		name     string
		revision string
		digest   string
		display  string
	}{
		{
			name:     "human-readable revision",
			revision: "v1.2.0",
			digest:   "sha256:" + strings.Repeat("b", 64),
			display:  "sha256:bbbbbbbbbbbb…",
		},
		{
			name:     "malformed digest",
			revision: "release/2026.11",
			digest:   "sha256:" + strings.Repeat("c", 13),
			display:  "sha256:" + strings.Repeat("c", 13),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := marketplaceDiscoveryRow("skill", "review", mpapi.AvailabilityAvailable)
			r.MarketplaceDiscovery.Item.Revision = tc.revision
			r.MarketplaceDiscovery.Item.ContentDigest = tc.digest

			m := modelWithSelectedRow(t, r)
			m.width = 100
			out := ansi.Strip(renderDetail(m))

			if !strings.Contains(out, "Revision:") || !strings.Contains(out, tc.revision) {
				t.Fatalf("summary omitted distinct revision %q:\n%s", tc.revision, out)
			}
			if !strings.Contains(out, tc.display) {
				t.Fatalf("summary digest display missing %q:\n%s", tc.display, out)
			}
		})
	}
}

// spec: tui-rendering/undescribed-mcp-server-renders-a-secret-safe-summary-in-detail
func TestRenderDetailUsesSecretSafeMCPFallback(t *testing.T) {
	const (
		urlPassword = "synthetic-url-password"
		querySecret = "synthetic-query-secret"
		headerValue = "synthetic-header-secret"
		oauthSecret = "synthetic-oauth-secret"
		envValue    = "synthetic-env-secret"
		argValue    = "synthetic-argument-secret"
	)
	remote := mkRow("remote-summary", withKind(ir.KindMcpServer))
	remote.Artifact.Resource = ir.NewMcpServerWithOptions(
		"remote-summary", "", nil,
		map[string]string{"TOKEN": envValue}, nil, ir.SourceRef{},
		ir.WithMcpURL("https://user:"+urlPassword+"@example.invalid/mcp?token="+querySecret+"#synthetic-fragment"),
		ir.WithMcpHeaders(map[string]string{"Authorization": headerValue}),
		ir.WithMcpOAuth("synthetic-client", oauthSecret, ""),
	)
	stdio := mkRow("stdio-summary", withKind(ir.KindMcpServer))
	stdio.Artifact.Resource = ir.NewMcpServer(
		"stdio-summary", "/opt/mcp-tools/bin/npx",
		[]string{"-y", "@org/mcp-server", "--token", argValue},
		map[string]string{"TOKEN": envValue}, nil, ir.SourceRef{},
	)
	ambiguous := mkRow("ambiguous-summary", withKind(ir.KindMcpServer))
	ambiguous.Artifact.Resource = ir.NewMcpServer(
		"ambiguous-summary", "/usr/bin/tool --token base64/"+argValue, nil, nil, nil, ir.SourceRef{},
	)
	malformed := mkRow("malformed-summary", withKind(ir.KindMcpServer))
	malformed.Artifact.Resource = ir.NewMcpServerWithOptions(
		"malformed-summary", "", nil, nil, nil, ir.SourceRef{},
		ir.WithMcpURL("https://example.invalid/%zz?token="+querySecret),
	)

	renderers := []struct {
		name string
		view func(row) string
	}{
		{name: "selected resource", view: func(r row) string { return renderDetail(modelWithSelectedRow(t, r)) }},
		{name: "Marketplace metadata", view: func(r row) string { return renderMarketplaceDetailContent(newTheme(true), r) }},
	}
	assertVisible := func(tb *testing.T, name, output, expected string, forbidden ...string) {
		tb.Helper()
		if !strings.Contains(output, expected) {
			tb.Fatalf("%s did not render the expected MCP summary", name)
		}
		for _, value := range forbidden {
			if strings.Contains(output, value) {
				tb.Fatalf("%s rendered a sensitive MCP value", name)
			}
		}
	}
	for _, renderer := range renderers {
		t.Run(renderer.name+"/remote", func(t *testing.T) {
			out := ansi.Strip(renderer.view(remote))
			assertVisible(t, renderer.name, out, "Remote MCP server: https://example.invalid/mcp",
				"https://user:", urlPassword, querySecret, "synthetic-fragment", headerValue, oauthSecret, envValue)
		})
		t.Run(renderer.name+"/stdio", func(t *testing.T) {
			out := ansi.Strip(renderer.view(stdio))
			assertVisible(t, renderer.name, out, "Command: npx", "mcp-tools", "-y", "@org/mcp-server", "--token", argValue, envValue)
		})
		t.Run(renderer.name+"/ambiguous stdio", func(t *testing.T) {
			out := ansi.Strip(renderer.view(ambiguous))
			if strings.Contains(out, "Command:") || strings.Contains(out, argValue) {
				t.Fatalf("%s rendered an ambiguous MCP command", renderer.name)
			}
		})
		t.Run(renderer.name+"/malformed URL", func(t *testing.T) {
			out := ansi.Strip(renderer.view(malformed))
			if strings.Contains(out, "example.invalid") || strings.Contains(out, querySecret) {
				t.Fatalf("%s rendered an invalid MCP URL", renderer.name)
			}
		})
	}
}
