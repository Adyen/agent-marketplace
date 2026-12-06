package tui

import (
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"strings"
	"testing"
)

func progressTestModel(t *testing.T) Model {
	t.Helper()
	m := NewModel(t.TempDir(), t.TempDir())
	m.loading = false
	m.driftAssessment = driftFailed
	return m
}

// TestUnobservedOperationShowsGenericRunning covers lifecycle paths that
// emit no phase observations: the status bar falls back to a generic running
// label rather than inventing phases.
// spec: session-feedback/no-observer
func TestUnobservedOperationShowsGenericRunning(t *testing.T) {
	m := progressTestModel(t)
	m.beginOperationProgress("sync", 0)
	m.syncing = true
	footer := renderFooter(m)
	if !strings.Contains(footer, "running") && !strings.Contains(footer, "syncing") {
		t.Fatalf("unobserved operation did not show generic running: %q", footer)
	}
	if strings.Contains(footer, string(pipeline.PhaseMaterialize)) {
		t.Fatalf("unobserved operation invented a phase: %q", footer)
	}
}

// TestProgressRejectsStaleDuplicateAndFinishedEvents keys progress to the
// active operation identity, applicable request generation, and a monotonic
// sequence: out-of-order, duplicate, foreign and post-finish observations
// must not alter phase, diagnostics, success, or serialization.
// spec: session-feedback/late-progress
func TestProgressRejectsStaleDuplicateAndFinishedEvents(t *testing.T) {
	m := progressTestModel(t)
	m.beginOperationProgress("sync", 7)

	foreign := operationProgressMsg{operation: m.progress.Operation() + 99, generation: 7, sequence: 1, phase: "x"}
	next, _ := m.Update(foreign)
	m = next.(Model)
	if m.operationPhase != "" {
		t.Fatal("foreign operation observation changed the active phase")
	}

	wrongGeneration := operationProgressMsg{operation: m.progress.Operation(), generation: 8, sequence: 1, phase: "x"}
	next, _ = m.Update(wrongGeneration)
	m = next.(Model)
	if m.operationPhase != "" {
		t.Fatal("wrong-generation observation changed the active phase")
	}

	first := operationProgressMsg{operation: m.progress.Operation(), generation: 7, sequence: 1, phase: "one"}
	next, _ = m.Update(first)
	m = next.(Model)
	if m.operationPhase != "one" {
		t.Fatalf("in-order observation was not accepted: %q", m.operationPhase)
	}

	for _, replay := range []operationProgressMsg{
		{operation: m.progress.Operation(), generation: 7, sequence: 1, phase: "stale"},
		{operation: m.progress.Operation(), generation: 7, sequence: 0, phase: "older"},
	} {
		next, _ = m.Update(replay)
		m = next.(Model)
		if m.operationPhase != "one" {
			t.Fatalf("out-of-order observation %v changed the active phase to %q", replay.sequence, m.operationPhase)
		}
	}
	if len(m.errs) > 0 || m.operations.Active != nil {
		t.Fatal("observations mutated diagnostics or operation serialization")
	}

	// A finished operation rejects every later observation.
	m.clearOperationProgress()
	late := operationProgressMsg{operation: 1, generation: 7, sequence: 2, phase: "late"}
	next, _ = m.Update(late)
	m = next.(Model)
	if m.operationPhase != "" {
		t.Fatal("post-finish observation resurrected a phase")
	}
}
