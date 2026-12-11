package main

import (
	"context"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/harness"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"testing"
)

// devinMcpArtifact builds one selected Devin MCP resource.
func devinMcpArtifact(name, command string) resolver.ResolvedArtifact {
	return resolver.ResolvedArtifact{
		Entry: catalog.Entry{Name: name,
			Resource: ir.NewMcpServer(name, command, nil, nil, nil, ir.SourceRef{})},
		Source:    config.RepoCommitted,
		Harnesses: []hcc.Target{hcc.TargetDevin},
	}
}

// prepareTwoDevinConflicts writes an mcp_config.json holding TWO hand-written
// entries whose keys match two selected MCP servers but whose values differ.
// It is the fixture every "one answer must authorize exactly one entry" attack
// below needs.
func prepareTwoDevinConflicts(t *testing.T, repoRoot string) (mcpPath string, selection []resolver.ResolvedArtifact) {
	t.Helper()
	outDir := filepath.Join(repoRoot, ".devin")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mcpPath = filepath.Join(outDir, harness.DevinMcpConfigFile)
	body := "{\n  \"mcpServers\": {\n" +
		"    \"aaa-first\": { \"command\": \"/usr/local/bin/first\", \"env\": { \"TOKEN\": \"" + conflictSecret + "-A\" } },\n" +
		"    \"zzz-second\": { \"command\": \"/usr/local/bin/second\", \"env\": { \"TOKEN\": \"" + conflictSecret + "-B\" } }\n" +
		"  }\n}\n"
	if err := os.WriteFile(mcpPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	selection = []resolver.ResolvedArtifact{
		devinMcpArtifact("aaa-first", "generated-first"),
		devinMcpArtifact("zzz-second", "generated-second"),
	}
	if _, err := materialize.Run(context.Background(), repoRoot, selection); err != nil {
		t.Fatalf("seed sync: %v", err)
	}
	return mcpPath, selection
}
