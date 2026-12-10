package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/devincli"
	"github.com/Adyen/agent-marketplace/internal/harness"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// conflictSecret is a recognizable non-credential stand-in for MCP entry
// content. No repair output may ever contain it.
const conflictSecret = "NOT-A-REAL-SECRET-c0ffee"

func conflictGeneratedPromptPart() string {
	sum := sha256.Sum256([]byte(`{"command":"generated-binary"}`))
	return "with the entry generated for resource \"genai-atlassian\" (generated value digest sha256:" + hex.EncodeToString(sum[:]) + ")? this deletes the existing value [y/N]"
}

// prepareDevinConflictFixture reproduces the state a beta tester could not get
// out of: a hand-written mcp_config.json entry whose KEY equals a selected MCP
// server's key but whose VALUE differs, with no ownership state for the root.
// Sync reports a collision and installs nothing; adoption and orphan removal
// both decline to describe it.
func prepareDevinConflictFixture(t *testing.T, repoRoot string) (mcpPath string, selection []resolver.ResolvedArtifact) {
	t.Helper()
	outDir := filepath.Join(repoRoot, ".devin")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mcpPath = filepath.Join(outDir, harness.DevinMcpConfigFile)
	body := "{\n  \"mcpServers\": {\n    \"genai-atlassian\": { \"command\": \"/usr/local/bin/atlassian-mcp\", \"env\": { \"TOKEN\": \"" +
		conflictSecret + "\" } }\n  }\n}\n"
	if err := os.WriteFile(mcpPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	selection = []resolver.ResolvedArtifact{{
		Entry: catalog.Entry{Name: "genai-atlassian",
			Resource: ir.NewMcpServer("genai-atlassian", "generated-binary", nil, nil, nil, ir.SourceRef{})},
		Source:    config.RepoCommitted,
		Harnesses: []hcc.Target{hcc.TargetDevin},
	}}
	if _, err := materialize.Run(context.Background(), repoRoot, selection); err != nil {
		t.Fatalf("seed sync: %v", err)
	}
	return mcpPath, selection
}

// TestDoctorRepairConflictPromptsPerEntry pins the interactive contract and the
// full loop: on a TTY the user is asked per entry; declining leaves the file
// byte-identical; confirming replaces the entry, and the next sync is clean.
// spec: owned-entry-reconciliation/replacement-confirmation-names-the-written-resource
func TestDoctorRepairConflictPromptsPerEntry(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	tests := []struct {
		name         string
		answers      string
		wantReplaced bool
		wantOut      []string
	}{
		{
			name:         "declining leaves the entry byte-identical",
			answers:      "n\n",
			wantReplaced: false,
			wantOut: []string{
				"replace mcp-server \"genai-atlassian\" in mcp_config.json " + conflictGeneratedPromptPart(),
				"declined: mcp-server \"genai-atlassian\" in mcp_config.json left unchanged (the existing value is kept)",
			},
		},
		{
			name:         "an empty answer is a decline",
			answers:      "\n",
			wantReplaced: false,
			wantOut:      []string{"declined: mcp-server \"genai-atlassian\" in mcp_config.json left unchanged (the existing value is kept)"},
		},
		{
			name:         "confirming replaces exactly that entry",
			answers:      "y\n",
			wantReplaced: true,
			wantOut:      []string{"replaced mcp-server \"genai-atlassian\" in mcp_config.json with the generated entry"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repoRoot, _ := devinDoctorEnv(t)
			mcpPath, selection := prepareDevinConflictFixture(t, repoRoot)
			before, err := os.ReadFile(mcpPath)
			if err != nil {
				t.Fatal(err)
			}

			var out bytes.Buffer
			if err := runDoctor(doctorOptions{
				out:     &out,
				in:      strings.NewReader(tc.answers),
				isTTY:   true,
				repair:  true,
				probe:   staticProbe(devincli.Probe{Status: devincli.StatusNotInstalled}),
				resolve: staticResolve(selection),
			}); err != nil {
				t.Fatalf("repair must exit 0 when repaired or declined: %v\n%s", err, out.String())
			}
			for _, want := range tc.wantOut {
				if !strings.Contains(out.String(), want) {
					t.Fatalf("repair output missing %q, got:\n%s", want, out.String())
				}
			}
			after, err := os.ReadFile(mcpPath)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.wantReplaced {
				if !bytes.Equal(before, after) {
					t.Fatalf("a declined replacement changed the file:\nbefore:\n%s\nafter:\n%s", before, after)
				}
				return
			}
			if strings.Contains(string(after), conflictSecret) {
				t.Fatalf("the confirmed replacement kept the old value:\n%s", after)
			}
			if !strings.Contains(string(after), "generated-binary") {
				t.Fatalf("the confirmed replacement did not install the generated entry:\n%s", after)
			}
			// The loop is open: sync no longer collides and repair is clean.
			report, err := materialize.Run(context.Background(), repoRoot, selection)
			if err != nil {
				t.Fatalf("re-sync: %v", err)
			}
			for _, d := range report.Diags {
				if d.Code == diag.CodeOwnershipUnmanagedKey {
					t.Fatalf("the collision survived the replacement: %s", d.Message)
				}
			}
			if devinRepairPreview(t, repoRoot, selection).Actionable() {
				t.Fatal("the replaced entry is still nominated after a clean re-sync")
			}
		})
	}
}
