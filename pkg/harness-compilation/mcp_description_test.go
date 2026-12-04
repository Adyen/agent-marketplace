package harnesscompile

import (
	"bytes"
	"testing"
	"testing/fstest"

	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/bundle"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ingest/gemini"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

var mcpDescriptionTargets = []Target{TargetClaude, TargetFactory, TargetCursor, TargetWindsurf, TargetGemini, TargetDevin, TargetCodex, TargetOpenCode}

// spec: harness-compilation/mcp-server-description-propagates-to-catalog-without-breaking-native-mcp-compilation
func TestMCPLegacyDescriptionCanonicalRoundTrip(t *testing.T) {
	tests := []struct {
		name        string
		key         string
		rawJSON     string
		legacyValue any
		display     string
		gemini      bool
	}{
		{"null", "description", `null`, nil, "", false},
		{"Gemini null", "description", `null`, nil, "", true},
		{"legacy object", "description", `{"label":"old"}`, map[string]any{"label": "old"}, "", false},
		{"capitalized alias", "Description", `"Docs"`, "Docs", "", false},
		{"Gemini capitalized alias", "Description", `"Docs"`, "Docs", "", true},
		{"Gemini reference", "description", `"Uses $DOCS_ROOT"`, "Uses ${DOCS_ROOT}", "Uses ${DOCS_ROOT}", true},
		{"shared reference", "description", `"Uses $DOCS_ROOT"`, "Uses $DOCS_ROOT", "Uses $DOCS_ROOT", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			legacy := ir.NewMcpServer("server", "node", nil, nil, map[string]any{tc.key: tc.legacyValue}, ir.SourceRef{File: "mcp.json"})
			legacyArtifact, err := hccartifact.FromIR(legacy)
			if err != nil {
				t.Fatalf("FromIR legacy description: %v", err)
			}

			t.Run("source", func(t *testing.T) {
				source := fstest.MapFS{"mcp.json": {Data: []byte(`{"mcpServers":{"server":{"command":"node","` + tc.key + `":` + tc.rawJSON + `}}}`)}}
				var servers []*ir.McpServer
				if tc.gemini {
					servers, _, err = gemini.LoadMcpServers(source, "mcp.json")
				} else {
					servers, err = bundle.LoadMcpServers(source, "mcp.json")
				}
				if err != nil {
					t.Fatalf("LoadMcpServers: %v", err)
				}
				if len(servers) != 1 {
					t.Fatalf("LoadMcpServers returned %d resources, want 1", len(servers))
				}
				server := servers[0]
				if server.Description != tc.display {
					t.Fatalf("typed description = %q, want %q", server.Description, tc.display)
				}
				sourceArtifact, err := hccartifact.FromIR(server)
				if err != nil {
					t.Fatalf("FromIR source description: %v", err)
				}
				if !bytes.Equal(sourceArtifact.Payload, legacyArtifact.Payload) || sourceArtifact.Manifest.ContentDigest != legacyArtifact.Manifest.ContentDigest {
					t.Fatalf("source changed historical canonical payload or digest:\nsource: %s\nlegacy: %s", sourceArtifact.Payload, legacyArtifact.Payload)
				}

				if tc.rawJSON == `null` {
					plain := ir.NewMcpServer("server", "node", nil, nil, nil, ir.SourceRef{File: "mcp.json"})
					for _, target := range mcpDescriptionTargets {
						if target == TargetOpenCode {
							continue
						}
						t.Run(string(target), func(t *testing.T) {
							assertSameMcpNativeOutput(t, target, plain, server)
						})
					}
				}
			})

			t.Run("archive", func(t *testing.T) {
				decoded, err := hccartifact.DecodeResource(legacyArtifact.Manifest.Kind, legacyArtifact.Payload)
				if err != nil {
					t.Fatalf("DecodeResource legacy description: %v", err)
				}
				server, ok := decoded.(*ir.McpServer)
				if !ok {
					t.Fatalf("DecodeResource returned %T, want *ir.McpServer", decoded)
				}
				if server.Description != tc.display {
					t.Fatalf("decoded typed description = %q, want %q", server.Description, tc.display)
				}
				roundTrip, err := hccartifact.FromIR(server)
				if err != nil {
					t.Fatalf("FromIR decoded legacy description: %v", err)
				}
				if !bytes.Equal(roundTrip.Payload, legacyArtifact.Payload) || roundTrip.Manifest.ContentDigest != legacyArtifact.Manifest.ContentDigest {
					t.Fatalf("archive round-trip changed historical canonical payload or digest:\nround-trip: %s\nlegacy: %s", roundTrip.Payload, legacyArtifact.Payload)
				}
			})
		})
	}
}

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

	for _, target := range mcpDescriptionTargets {
		t.Run(string(target), func(t *testing.T) {
			assertSameMcpNativeOutput(t, target, undescribedServers[0], describedServers[0])
			if target != TargetOpenCode {
				assertSameMcpNativeOutput(t, target, undescribedServers[0], legacy)
			}
		})
	}
}

func TestMCPExplicitEmptyDescriptionKeepsLegacyCanonicalPayload(t *testing.T) {
	source := fstest.MapFS{".mcp.json": {Data: []byte(`{"mcpServers":{"server":{"command":"node","description":""}}}`)}}
	servers, err := bundle.LoadMcpServers(source, ".mcp.json")
	if err != nil {
		t.Fatalf("LoadMcpServers explicit empty fixture: %v", err)
	}
	if len(servers) != 1 || servers[0].Description != "" || !servers[0].DescriptionSet {
		t.Fatalf("explicit empty MCP description = %#v", servers)
	}
	if _, retained := servers[0].Extra["description"]; retained {
		t.Fatal("explicit empty description remained an untyped MCP extra")
	}

	legacy := ir.NewMcpServer("server", "node", nil, nil, map[string]any{"description": ""}, ir.SourceRef{File: ".mcp.json"})
	legacyArtifact, err := hccartifact.FromIR(legacy)
	if err != nil {
		t.Fatalf("FromIR legacy explicit empty: %v", err)
	}
	artifact, err := hccartifact.FromIR(servers[0])
	if err != nil {
		t.Fatalf("FromIR explicit empty: %v", err)
	}
	if !bytes.Equal(legacyArtifact.Payload, artifact.Payload) || legacyArtifact.Manifest.ContentDigest != artifact.Manifest.ContentDigest {
		t.Fatalf("explicit empty description changed canonical payload: %s", artifact.Payload)
	}
	if !bytes.Contains(artifact.Payload, []byte(`"description":""`)) {
		t.Fatalf("explicit empty description omitted from payload: %s", artifact.Payload)
	}

	decoded, err := hccartifact.DecodeResource(artifact.Manifest.Kind, artifact.Payload)
	if err != nil {
		t.Fatalf("DecodeResource explicit empty: %v", err)
	}
	decodedServer, ok := decoded.(*ir.McpServer)
	if !ok || decodedServer.Description != "" || !decodedServer.DescriptionSet {
		t.Fatalf("decoded explicit empty MCP = %#v", decoded)
	}
	roundTrip, err := hccartifact.FromIR(decodedServer)
	if err != nil {
		t.Fatalf("FromIR decoded explicit empty: %v", err)
	}
	if !bytes.Equal(roundTrip.Payload, artifact.Payload) {
		t.Fatalf("round-trip changed payload: %s", roundTrip.Payload)
	}

	absentSource := fstest.MapFS{".mcp.json": {Data: []byte(`{"mcpServers":{"server":{"command":"node"}}}`)}}
	absentServers, err := bundle.LoadMcpServers(absentSource, ".mcp.json")
	if err != nil {
		t.Fatalf("LoadMcpServers absent fixture: %v", err)
	}
	if absentServers[0].DescriptionSet {
		t.Fatal("absent description marked as set")
	}
	absentArtifact, err := hccartifact.FromIR(absentServers[0])
	if err != nil {
		t.Fatalf("FromIR absent description: %v", err)
	}
	if bytes.Contains(absentArtifact.Payload, []byte(`"description"`)) {
		t.Fatalf("absent description emitted in payload: %s", absentArtifact.Payload)
	}
	absentDecoded, err := hccartifact.DecodeResource(absentArtifact.Manifest.Kind, absentArtifact.Payload)
	if err != nil {
		t.Fatalf("DecodeResource absent description: %v", err)
	}
	if absentDecoded.(*ir.McpServer).DescriptionSet {
		t.Fatal("decoded absent description marked as set")
	}

	for _, target := range mcpDescriptionTargets {
		t.Run(string(target), func(t *testing.T) {
			assertSameMcpNativeOutput(t, target, absentServers[0], servers[0])
		})
	}
}

func assertSameMcpNativeOutput(t *testing.T, target Target, want, got ir.Resource) {
	t.Helper()
	plain, err := Compile(want, target)
	if err != nil {
		t.Fatalf("Compile reference MCP: %v", err)
	}
	output, err := Compile(got, target)
	if err != nil {
		t.Fatalf("Compile described MCP: %v", err)
	}
	if len(output.Artifacts) != len(plain.Artifacts) || len(output.Artifacts) == 0 {
		t.Fatalf("artifact count = %d, want %d non-empty artifacts", len(output.Artifacts), len(plain.Artifacts))
	}
	for i := range plain.Artifacts {
		if output.Artifacts[i].Path != plain.Artifacts[i].Path || !bytes.Equal(output.Artifacts[i].Bytes, plain.Artifacts[i].Bytes) {
			t.Fatalf("description changed native MCP output for %s", target)
		}
	}
}
