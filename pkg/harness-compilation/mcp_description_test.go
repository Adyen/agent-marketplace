package harnesscompile

import (
	"bytes"
	"testing"
	"testing/fstest"

	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/bundle"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

// spec: harness-compilation/mcp-server-description-propagates-to-catalog-without-breaking-native-mcp-compilation
func TestMCPDescriptionIngestsWithoutChangingNativeOutput(t *testing.T) {
	const description = "Reads project documentation."
	source := fstest.MapFS{".mcp.json": {Data: []byte(`{"mcpServers":{"server":{"command":"node","description":"Reads project documentation."}}}`)}}
	describedServers, err := bundle.LoadMcpServers(source, ".mcp.json")
	if err != nil {
		t.Fatalf("LoadMcpServers described fixture: %v", err)
	}
	if len(describedServers) != 1 || describedServers[0].Description != description {
		t.Fatalf("ingested MCP description = %#v", describedServers)
	}
	if _, retained := describedServers[0].Extra["description"]; retained {
		t.Fatal("description remained an untyped MCP extra")
	}

	undescribedSource := fstest.MapFS{".mcp.json": {Data: []byte(`{"mcpServers":{"server":{"command":"node"}}}`)}}
	undescribedServers, err := bundle.LoadMcpServers(undescribedSource, ".mcp.json")
	if err != nil {
		t.Fatalf("LoadMcpServers undescribed fixture: %v", err)
	}
	if len(undescribedServers) != 1 || undescribedServers[0].Description != "" {
		t.Fatalf("undescribed MCP = %#v", undescribedServers)
	}

	legacy := ir.NewMcpServer("server", "node", nil, nil, map[string]any{"description": description}, ir.SourceRef{File: ".mcp.json"})
	typed := ir.NewMcpServerWithOptions("server", "node", nil, nil, nil, ir.SourceRef{File: ".mcp.json"}, ir.WithMcpDescription(description))
	if typed.Description != description {
		t.Fatalf("WithMcpDescription value = %q", typed.Description)
	}
	legacyArtifact, err := hccartifact.FromIR(legacy)
	if err != nil {
		t.Fatalf("FromIR legacy description extra: %v", err)
	}
	typedArtifact, err := hccartifact.FromIR(describedServers[0])
	if err != nil {
		t.Fatalf("FromIR typed description: %v", err)
	}
	if !bytes.Equal(legacyArtifact.Payload, typedArtifact.Payload) {
		t.Fatal("typed MCP description changed the historical canonical payload")
	}
	decoded, err := hccartifact.DecodeResource(typedArtifact.Manifest.Kind, typedArtifact.Payload)
	if err != nil {
		t.Fatalf("DecodeResource: %v", err)
	}
	decodedServer, ok := decoded.(*ir.McpServer)
	if !ok || decodedServer.Description != description {
		t.Fatalf("decoded MCP description = %#v", decoded)
	}
	if _, retained := decodedServer.Extra["description"]; retained {
		t.Fatal("decoded description remained an untyped MCP extra")
	}

	targets := []Target{TargetClaude, TargetFactory, TargetCursor, TargetWindsurf, TargetGemini, TargetDevin, TargetCodex, TargetOpenCode}
	for _, target := range targets {
		t.Run(string(target), func(t *testing.T) {
			plain, err := Compile(undescribedServers[0], target)
			if err != nil {
				t.Fatalf("Compile undescribed MCP: %v", err)
			}
			got, err := Compile(describedServers[0], target)
			if err != nil {
				t.Fatalf("Compile described MCP: %v", err)
			}
			if len(got.Artifacts) != len(plain.Artifacts) || len(got.Artifacts) == 0 {
				t.Fatalf("artifact count = %d, want %d non-empty artifacts", len(got.Artifacts), len(plain.Artifacts))
			}
			for i := range plain.Artifacts {
				if got.Artifacts[i].Path != plain.Artifacts[i].Path || !bytes.Equal(got.Artifacts[i].Bytes, plain.Artifacts[i].Bytes) {
					t.Fatalf("description changed native MCP output for %s", target)
				}
			}
			if target != TargetOpenCode {
				legacyOutput, err := Compile(legacy, target)
				if err != nil {
					t.Fatalf("Compile legacy description extra: %v", err)
				}
				if len(legacyOutput.Artifacts) != len(plain.Artifacts) || len(legacyOutput.Artifacts) == 0 {
					t.Fatalf("legacy artifact count = %d, want %d non-empty artifacts", len(legacyOutput.Artifacts), len(plain.Artifacts))
				}
				for i := range plain.Artifacts {
					if legacyOutput.Artifacts[i].Path != plain.Artifacts[i].Path || !bytes.Equal(legacyOutput.Artifacts[i].Bytes, plain.Artifacts[i].Bytes) {
						t.Fatalf("legacy description extra changed native MCP output for %s", target)
					}
				}
			}
		})
	}
}
