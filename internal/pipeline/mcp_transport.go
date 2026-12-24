package pipeline

import (
	"log/slog"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir/ext"
)

func applyMCPTransportOverrides(resolved []resolver.ResolvedArtifact, rules []config.MCPTransportOverride) []error {
	var warnings []error
	applied := 0
	for i := range resolved {
		entry := &resolved[i]
		server, ok := entry.Resource.(*ir.McpServer)
		if !ok || !entry.Source.IsMachineScope() || server.Disabled || server.URL == "" {
			continue
		}
		command, args, matched := config.MCPStdioFor(rules, server.URL)
		if !matched {
			continue
		}
		if reason := unsupportedMCPConnection(server); reason != "" {
			warnings = append(warnings, newDiagIssue(diag.Diagnostic{
				Code: diag.CodeMcpTransportNotApplied, Severity: diag.SeverityWarning, Resource: "mcp/" + entry.Name,
				Message: "the server stays remote because " + reason,
			}))
			continue
		}
		local := ir.NewMcpServer(server.Name(), command, args, nil, nil, server.Source)
		local.Description, local.DescriptionSet = server.Description, server.DescriptionSet
		local.DisabledSet = server.DisabledSet
		entry.Resource = local
		applied++
	}
	slog.Debug("MCP transport overrides", "applied", applied, "unsupported", len(warnings))
	return warnings
}

func unsupportedMCPConnection(server *ir.McpServer) string {
	transport, hasType := server.Extra["type"]
	switch {
	case server.Transport == "" && !hasType:
		return "its transport is not explicit"
	case server.Transport != "" && server.Transport != "http", hasType && transport != "http":
		return "its transport is not HTTP"
	case len(server.Headers) > 0:
		return "it has custom headers"
	case server.OAuthClientID != "" || server.OAuthClientSecret != "" || server.OAuthResource != "":
		return "it has OAuth settings"
	case server.Command != "" || server.Args != nil || server.Cwd != "" || server.Env != nil:
		return "it has process settings"
	case server.Ext != (ext.Bag{}) || len(server.Extra) > 1 || len(server.Extra) == 1 && !hasType:
		return "it has additional settings"
	default:
		return ""
	}
}
