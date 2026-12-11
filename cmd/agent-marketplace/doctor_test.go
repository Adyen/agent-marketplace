package main

import (
	"bytes"
	"context"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/devincli"
	"github.com/Adyen/agent-marketplace/internal/harness"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorCommandReportsDetectedHarnessAndInstallRoots(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	codexHome := filepath.Join(t.TempDir(), "codex-home")
	t.Setenv("CODEX_HOME", codexHome)

	repoRoot := t.TempDir()
	canonicalRepo, _ := ownership.CanonicalRoot(repoRoot)
	canonicalHome, _ := ownership.CanonicalRoot(homeDir)
	canonicalCodexHome, _ := ownership.CanonicalRoot(codexHome)
	writeClaudePluginSkill(t, repoRoot, "doctor-skill")
	withWorkingDir(t, repoRoot)

	output, err := executeCommand("doctor")
	if err != nil {
		t.Fatalf("expected doctor command to succeed: %v\n%s", err, output)
	}

	for _, needle := range []string{
		"agent-marketplace doctor",
		"detected harness: claude",
		"diagnostic codes: harness-compilation/diag/codes.md",
		filepath.Join(repoRoot, ".factory"),
		filepath.Join(homeDir, ".factory"),
		// Devin's canonical roots and its bidirectional capability set are
		// reported like every other target's: "Help text, status, list badges,
		// conversion allowlists, and target displays include Devin".
		filepath.Join(repoRoot, ".devin"),
		filepath.Join(homeDir, ".config", "devin"),
		"devin repo=",
		"Codex repo=repo-agents=" + filepath.Join(canonicalRepo, ".agents") + ", repo-codex=" + filepath.Join(canonicalRepo, ".codex"),
		"machine=machine-agents=" + filepath.Join(canonicalHome, ".agents") + ", machine-codex=" + canonicalCodexHome,
		"capabilities=compile,ingest,convert,tui",
	} {
		if !strings.Contains(output, needle) {
			t.Fatalf("expected doctor output to contain %q, got:\n%s", needle, output)
		}
	}
}

// devinDoctorEnv isolates HOME, the caches, and the ownership state root, then
// points the process at an empty repo.
func devinDoctorEnv(t *testing.T) (repoRoot, home string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(t.TempDir(), "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	repoRoot = t.TempDir()
	withWorkingDir(t, repoRoot)
	return repoRoot, home
}

func staticProbe(probe devincli.Probe) func(context.Context) devincli.Probe {
	return func(context.Context) devincli.Probe { return probe }
}

// staticResolve pins the selection a repair measures "exact current desired
// matches" against, so the contract is tested against a known desired set
// rather than against whatever a cloned registry happens to provide.
func staticResolve(selection []resolver.ResolvedArtifact) func(context.Context, string) ([]resolver.ResolvedArtifact, error) {
	return func(context.Context, string) ([]resolver.ResolvedArtifact, error) { return selection, nil }
}

// prepareDevinRepairFixture syncs one Devin MCP server and then drops the
// durable ownership record, which is the state `doctor --repair` exists for:
// "Missing or corrupt ownership state makes all existing aggregate entries
// unmanaged".
func prepareDevinRepairFixture(t *testing.T, repoRoot string) (mcpPath string, selection []resolver.ResolvedArtifact) {
	t.Helper()
	selection = []resolver.ResolvedArtifact{{
		Entry:     catalog.Entry{Name: "managed", Resource: ir.NewMcpServer("managed", "managed-binary", nil, nil, nil, ir.SourceRef{})},
		Source:    config.RepoCommitted,
		Harnesses: []hcc.Target{hcc.TargetDevin},
	}}
	if _, err := materialize.Run(context.Background(), repoRoot, selection); err != nil {
		t.Fatalf("seed sync: %v", err)
	}
	outDir := filepath.Join(repoRoot, ".devin")
	store, err := ownership.Open(outDir)
	if err != nil {
		t.Fatalf("open ownership store: %v", err)
	}
	if err := os.Remove(store.StateFile()); err != nil {
		t.Fatalf("drop ownership state: %v", err)
	}
	return filepath.Join(outDir, harness.DevinMcpConfigFile), selection
}

func devinRepairPreview(t *testing.T, repoRoot string, selection []resolver.ResolvedArtifact) *materialize.RepairPreview {
	t.Helper()
	preview, err := materialize.DevinRepairPreview(context.Background(), repoRoot, selection)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	return preview
}

// TestDoctorRepairYesAdoptsWithoutPrompting pins "`doctor --repair --yes`
// adopts exact current desired matches without prompting".
func TestDoctorRepairYesAdoptsWithoutPrompting(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	repoRoot, _ := devinDoctorEnv(t)
	mcpPath, selection := prepareDevinRepairFixture(t, repoRoot)
	before, err := os.ReadFile(mcpPath)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := runDoctor(doctorOptions{
		out:     &out,
		in:      strings.NewReader(""),
		isTTY:   false,
		repair:  true,
		yes:     true,
		probe:   staticProbe(devincli.Probe{Status: devincli.StatusNotInstalled}),
		resolve: staticResolve(selection),
	}); err != nil {
		t.Fatalf("--repair --yes must exit 0 on success: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "adopted 1 entr(y/ies) in mcp_config.json") {
		t.Fatalf("--yes did not report the adoption:\n%s", out.String())
	}
	if strings.Contains(out.String(), "[y/N]") {
		t.Fatalf("--yes must not prompt:\n%s", out.String())
	}
	after, err := os.ReadFile(mcpPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("adoption changed the aggregate bytes:\n%s", after)
	}
	if devinRepairPreview(t, repoRoot, selection).Actionable() {
		t.Fatal("the entry is still a candidate; --yes did not record ownership")
	}
}

func writeClaudePluginSkill(t *testing.T, root, name string) {
	t.Helper()
	writeFile(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"name":"test-plugin","version":"1.0.0"}`)
	writeFile(t, filepath.Join(root, "skills", name, "SKILL.md"), `---
name: `+name+`
description: Demo skill
metadata:
  tags:
    - demo
---

# Demo skill
`)
	if _, err := os.Stat(filepath.Join(root, ".claude-plugin", "plugin.json")); err != nil {
		t.Fatalf("expected Claude plugin marker: %v", err)
	}
}
