package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const proposeSourceURL = "https://platform.claude.com/docs/en/about-claude/models/overview.md"

func writeProposeTree(t *testing.T, catalogs map[string]string) string {
	t.Helper()
	root := t.TempDir()
	var lines []string
	for i, s := range sources {
		comma := ","
		if i == len(sources)-1 {
			comma = ""
		}
		lines = append(lines, fmt.Sprintf(`  %q: {"checked": "2026-09-23", "sha256": "%s"}%s`, s.Name, digest([]byte(s.Name)), comma))
	}
	files := map[string]string{baselinesPath: "{\n" + strings.Join(lines, "\n") + "\n}\n"}
	for harness, body := range catalogs {
		files[catalogPath(harness)] = body
	}
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func readProposeFile(t *testing.T, root, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func proposeReport(sources ...sourceReport) report {
	return report{Schema: 1, CheckedAt: "2026-10-19T05:04:13Z", Sources: sources}
}

// spec: model-catalog-audit/evidence-only-drift-does-not-edit-reviewed-data
func TestProposeReportsEvidenceDriftWithoutEditing(t *testing.T) {
	root := writeProposeTree(t, nil)
	before := readProposeFile(t, root, baselinesPath)
	newDigest := digest([]byte("new-claude"))
	r := proposeReport(
		sourceReport{Name: "claude-subagents", Status: "drift", ObservedSHA256: newDigest, Baseline: baseline{SHA256: digest([]byte("claude-subagents"))}, URL: "https://code.claude.com/docs/en/sub-agents.md", Findings: []finding{{Code: "source.evidence-changed"}}},
		sourceReport{Name: "codex-models", Status: "unknown", ObservedSHA256: newDigest, Findings: []finding{{Code: "source.evidence-changed"}}},
		sourceReport{Name: "cursor-models", Status: "drift", ObservedSHA256: "NOT-HEX", Findings: []finding{{Code: "source.evidence-changed"}}},
	)
	var out bytes.Buffer
	if err := run([]string{"propose", "--root", root}, strings.NewReader(mustJSON(t, r)), &out, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if readProposeFile(t, root, baselinesPath) != before {
		t.Fatal("evidence-only drift changed reviewed baselines")
	}
	for _, want := range []string{"Evidence drift requiring review (baselines unchanged)", "**claude-subagents**", short(newDigest), "**cursor-models**: observed digest is not", "**codex-models**: no freshness conclusion"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q from evidence alert:\n%s", want, out.String())
		}
	}
}

// spec: model-catalog-audit/mixed-proposal-separates-review-findings
// spec: model-catalog-audit/catalog-additions-do-not-acknowledge-evidence-drift
func TestProposeCatalogAdditionPreservesBaselines(t *testing.T) {
	const claudeCatalog = "schema: 1\nharness: claude\nsurfaces:\n  subagent:\n    model_field: model\nmodels:\n  anthropic/claude-opus-5:\n    model: claude-opus-5\n"
	root := writeProposeTree(t, map[string]string{"claude": claudeCatalog})
	before := readProposeFile(t, root, baselinesPath)
	path := filepath.Join(root, baselinesPath)
	stamp := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	r := proposeReport(
		sourceReport{Name: "claude-models", Harness: "claude", Status: "drift", URL: proposeSourceURL, ObservedSHA256: digest([]byte("new inventory")), Findings: []finding{
			{Code: "source.evidence-changed"},
			{Code: "catalog.model-missing", Model: "claude-sonnet-5-5"},
			{Code: "catalog.model-not-observed", Model: "claude-opus-5"},
		}},
		sourceReport{Name: "hook-claude", Harness: "claude", CatalogDomain: "hookpolicy", Status: "drift", ObservedSHA256: digest([]byte("new hooks")), Findings: []finding{{Code: "source.evidence-changed"}}},
	)
	var out bytes.Buffer
	if err := run([]string{"propose", "--root", root}, strings.NewReader(mustJSON(t, r)), &out, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readProposeFile(t, root, catalogPath("claude")), "  anthropic/claude-sonnet-5-5:\n    model: claude-sonnet-5-5\n") {
		t.Fatal("missing model did not produce an actual catalog addition")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if readProposeFile(t, root, baselinesPath) != before || !info.ModTime().Equal(stamp) {
		t.Fatal("catalog proposal changed reviewed baseline bytes or metadata")
	}
	if strings.Contains(out.String(), "None.") || strings.Contains(readProposeFile(t, root, catalogPath("claude")), "TODO") {
		t.Fatal("empty sections or review comments in shipped YAML")
	}
	for _, want := range []string{"## Add claude-sonnet-5-5 to Claude", "| Model | Harness | Reasoning | Evidence |", "Not verified", "<details>", "claude-opus-5", "Evidence drift requiring review (baselines unchanged)", "**claude-models**", "**hook-claude**"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q from mixed proposal:\n%s", want, out.String())
		}
	}
}

// spec: model-catalog-audit/manual-candidates-remain-visible-without-file-edits
func TestProposeListsManualOnlyFindingsWithoutEditing(t *testing.T) {
	const geminiCatalog = "schema: 1\nharness: gemini\nsurfaces:\n  subagent:\n    model_field: model\nmodels:\n  google/gemini-3-pro:\n    model: gemini-3-pro\n"
	root := writeProposeTree(t, map[string]string{"gemini": geminiCatalog})
	baselinesBefore := readProposeFile(t, root, baselinesPath)
	r := proposeReport(
		sourceReport{Name: "gemini-models", Harness: "gemini", Status: "drift", Findings: []finding{{Code: "catalog.model-missing", Model: "gemma-4-31b-it"}}},
		sourceReport{Name: "hook-claude", Harness: "claude", CatalogDomain: "hookpolicy", Status: "drift", ObservedSHA256: digest([]byte("new hooks")), Findings: []finding{{Code: "source.evidence-changed"}}},
	)
	var out bytes.Buffer
	if err := run([]string{"propose", "--root", root}, strings.NewReader(mustJSON(t, r)), &out, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "### Needs a manual catalog entry") || !strings.Contains(out.String(), "`gemma-4-31b-it`") {
		t.Fatalf("manual entry missing from body:\n%s", out.String())
	}
	if readProposeFile(t, root, baselinesPath) != baselinesBefore || readProposeFile(t, root, catalogPath("gemini")) != geminiCatalog {
		t.Fatal("manual-only proposal edited files")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	body, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
