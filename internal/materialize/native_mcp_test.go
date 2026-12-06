package materialize

import (
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/jsonc"
	"os"
	"path/filepath"
	"testing"
)

func nativeMCPServerResources(t testing.TB, target hcc.Target, source config.Source) []resolver.ResolvedArtifact {
	t.Helper()
	sourceRoot := t.TempDir()
	definitionPath := filepath.Join(sourceRoot, ".mcp.json")
	definition := []byte(`{"mcpServers":{"first":{"command":"echo","args":["first"]},"second":{"command":"echo","args":["second"]}}}`)
	if err := os.WriteFile(definitionPath, definition, 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := catalog.LoadWithOptions(sourceRoot, "claude", catalog.IngestOptions{LegacyBareMCP: true})
	if err != nil {
		t.Fatalf("Claude MCP catalog: %v", err)
	}
	resources := make([]resolver.ResolvedArtifact, 0, 2)
	for _, entry := range loaded.Entries {
		if entry.Kind != ir.KindMcpServer {
			continue
		}
		entry.Path = definitionPath
		resources = append(resources, resolver.ResolvedArtifact{
			Entry:       entry,
			Source:      source,
			RegistryURL: sourceRoot,
			CatalogKey:  sourceRoot,
			V4Kind:      config.V4SourceDirectory,
			Harnesses:   []hcc.Target{target},
		})
	}
	if len(resources) != 2 {
		t.Fatalf("Claude MCP resources = %d, want two: %+v", len(resources), loaded.Entries)
	}
	return resources
}

func nativeMCPResources(target hcc.Target, source config.Source) []resolver.ResolvedArtifact {
	resources := make([]resolver.ResolvedArtifact, 0, 2)
	for _, name := range []string{"first", "second"} {
		resources = append(resources, resolver.ResolvedArtifact{
			Entry: catalog.Entry{
				Name:     name,
				Kind:     ir.KindMcpServer,
				Resource: ir.NewMcpServer(name, "echo", []string{name}, nil, nil, ir.SourceRef{}),
			},
			Source:    source,
			Harnesses: []hcc.Target{target},
		})
	}
	return resources
}

func nativeSourceBackedMCPResources(t testing.TB, target hcc.Target, source config.Source) []resolver.ResolvedArtifact {
	resources := nativeMCPServerResources(t, target, source)
	if target == hcc.TargetGemini {
		hook := ir.NewHook("audit", "PostToolUse", "echo audit", "command", nil, ir.SourceRef{})
		resources = append(resources, ingestedHookFixture(t, source, target, "audit", hook, nil))
	}
	return resources
}

func nativeMCPDocument(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	doc, err := jsonc.Parse("native.json", raw)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := doc.Decode(&value); err != nil {
		t.Fatal(err)
	}
	return value
}
