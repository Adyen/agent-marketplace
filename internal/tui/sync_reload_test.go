package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
)

// healthyAuthoritativeSnapshot is the accepted final-stage reload that ends
// a sync operation successfully.
func healthyAuthoritativeSnapshot(generation requestGeneration) snapshotLoadedMsg {
	return snapshotLoadedMsg{
		generation:      generation,
		mergedCfg:       &config.Config{},
		driftAssessment: driftReady,
	}
}

func beginSyncOperation(t *testing.T) Model {
	t.Helper()
	m := progressTestModel(t)
	m.syncing = true
	m.beginOperationProgress("sync", m.requests.Active(requestSnapshot))
	return m
}

// TestSyncDoneKeepsOperationActiveThroughAuthoritativeReload proves pipeline
// completion alone cannot claim success: syncing, phase observation, and the
// reload phase stay active and no "Sync complete" toast appears until the
// accepted healthy snapshot ends the operation.
// spec: session-feedback/phase-observed-before-completion
func TestSyncDoneKeepsOperationActiveThroughAuthoritativeReload(t *testing.T) {
	m := beginSyncOperation(t)

	next, cmd := m.Update(syncDoneMsg{err: nil})
	m = next.(Model)
	if !m.syncing {
		t.Fatal("pipeline completion finished the sync before its authoritative reload")
	}
	if m.progress == nil {
		t.Fatal("pipeline completion cleared phase observation before reload")
	}
	if m.operationPhase != string(pipeline.PhaseReload) {
		t.Fatalf("active sync phase = %q, want %q during reload", m.operationPhase, pipeline.PhaseReload)
	}
	reload := m.requests.Active(requestSnapshot)
	if reload == 0 {
		t.Fatal("pipeline completion did not schedule an authoritative reload")
	}
	if strings.Contains(m.toast, "Sync complete") {
		t.Fatalf("pipeline completion claimed success before reload: %q", m.toast)
	}
	if cmd == nil {
		t.Fatal("pipeline completion did not emit the reload command")
	}

	next, _ = m.Update(healthyAuthoritativeSnapshot(reload))
	m = next.(Model)
	if m.syncing || m.progress != nil {
		t.Fatalf("accepted healthy reload did not finish the sync: syncing %t progress %v", m.syncing, m.progress)
	}
	if !strings.Contains(m.toast, "Sync complete") {
		t.Fatalf("accepted healthy reload did not report success: %q", m.toast)
	}
	if len(m.errs) != 0 {
		t.Fatalf("accepted healthy reload recorded diagnostics: %v", m.errs)
	}
}

// spec: tui-feedback/remaining-drift-after-sync-keeps-tui-open-with-diagnostics
// spec: tui-feedback/sync-reports-change-counts-and-records-them-in-the-activity-log-modal
func TestSyncQuitWithRemainingDriftStaysOpenWithDiagnostics(t *testing.T) {
	m := beginSyncOperation(t)
	m.quitAfterSync = true

	next, cmd := m.Update(syncDoneMsg{err: nil})
	m = next.(Model)
	if cmdProducesQuitMsg(cmd) {
		t.Fatal("sync+quit emitted tea.Quit before the authoritative reload")
	}
	reload := m.requests.Active(requestSnapshot)
	if reload == 0 {
		t.Fatal("pipeline completion did not schedule the authoritative reload")
	}

	next, cmd = m.Update(snapshotLoadedMsg{
		generation:      reload,
		mergedCfg:       &config.Config{},
		driftAssessment: driftReady,
		driftReport: materialize.DriftReport{
			Missing: []materialize.DriftItem{{Name: "skill/alpha-skill", Reason: materialize.DriftMissing}},
		},
	})
	m = next.(Model)
	if cmdProducesQuitMsg(cmd) {
		t.Fatal("sync+quit exited while the authoritative snapshot still had syncable drift")
	}
	if m.syncing || m.quitAfterSync {
		t.Fatalf("unresolved sync+quit did not settle back into the TUI: syncing %t quitAfterSync %t", m.syncing, m.quitAfterSync)
	}
	if m.driftReport.PendingCount() != 1 {
		t.Fatalf("authoritative drift report = %+v, want the unresolved resource", m.driftReport)
	}
	if len(m.warnings) == 0 {
		t.Fatal("unresolved post-sync drift was not surfaced as a diagnostic")
	}
	if want := "sync complete with 1 changes still pending"; m.toast != want {
		t.Fatalf("unresolved post-sync drift toast = %q, want %q", m.toast, want)
	}
	next, _ = m.Update(keyPress('N'))
	m = next.(Model)
	history := m.View().Content
	if !strings.Contains(history, "Sync incomplete:") {
		t.Fatalf("activity log did not record an incomplete sync:\n%s", history)
	}
	if !strings.Contains(history, "1 warnings") {
		t.Fatalf("activity log did not record the remaining-drift warning count:\n%s", history)
	}
	if strings.Contains(history, "Sync complete:") {
		t.Fatalf("activity log labeled a sync with remaining drift complete:\n%s", history)
	}
}

func TestSyncQuitWithFailedReloadAndBrokenDriftReturnsUnverified(t *testing.T) {
	m := beginSyncOperation(t)
	m.quitAfterSync = true

	next, _ := m.Update(syncDoneMsg{})
	m = next.(Model)
	reload := m.requests.Active(requestSnapshot)
	if reload == 0 {
		t.Fatal("pipeline completion did not schedule an authoritative reload")
	}

	msg := healthyAuthoritativeSnapshot(reload)
	msg.driftAssessment = driftFailed
	msg.driftReport.Broken = []materialize.DriftItem{{Name: "place:herdr-app", Reason: materialize.DriftBroken}}
	next, cmd := m.Update(msg)
	if !cmdProducesQuitMsg(cmd) {
		t.Fatal("sync+quit did not exit after the failed authoritative reload")
	}
	if err := next.(Model).syncQuitErr; !errors.Is(err, errResourceStateUnverified) {
		t.Fatalf("sync+quit error = %v, want resource state unverified", err)
	}
}
