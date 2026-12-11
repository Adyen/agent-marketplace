package main

import (
	"bytes"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"strings"
	"testing"
)

// TestSyncCheckSummaryKeepsTheDriftWording preserves the existing, correct
// message for real drift (files to write / remove).
// spec: hook-sync-diagnostics/drift-summaries-count-outputs-rather-than-skills
func TestSyncCheckSummaryKeepsTheDriftWording(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	report := driftOnlyReport(t)

	var buf bytes.Buffer
	err := writeSyncCheckSummary(&buf, report, nil, nil)
	if err == nil {
		t.Fatal("drifted report must return an error")
	}
	out := buf.String()
	if !strings.Contains(out, "out of sync") {
		t.Fatalf("drift summary lost its wording:\n%s", out)
	}
	if !strings.Contains(out, "(1 writes)") {
		t.Fatalf("drift summary lost the writes breakdown:\n%s", out)
	}
	if !strings.Contains(err.Error(), "1 outputs out of sync") {
		t.Fatalf("returned error = %q, want the outputs drift wording", err)
	}
}

// driftOnlyReport builds a report whose only drift is a file to write.
func driftOnlyReport(t *testing.T) *materialize.Report {
	t.Helper()
	return &materialize.Report{
		PerRoot: []materialize.TargetReport{{
			OutDir:  "/repo/.windsurf",
			Written: []string{"skills/some-skill/SKILL.md"},
		}},
	}
}
