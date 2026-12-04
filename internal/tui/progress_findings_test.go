package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/session"
)

// TestStaleProgressPollDoesNotSpawnPump proves an idle wake from a finished
// operation cannot reschedule the observation pump of a newer operation:
// the poll is bound to its source and dropped once the source is superseded.
func TestStaleProgressPollDoesNotSpawnPump(t *testing.T) {
	m := progressTestModel(t)
	m.beginOperationProgress("sync", 1)
	sourceA := m.progress
	if sourceA == nil {
		t.Fatal("sync progress source was not created")
	}

	// Operation A ends and B begins before A's idle pump wakes; the wake
	// arrives with A's source identity after it has been superseded.
	m.beginOperationProgress("update", 2)
	sourceB := m.progress
	if sourceB == nil {
		t.Fatal("update progress source was not created")
	}

	next, cmd := m.Update(operationProgressPollMsg{source: sourceA})
	m = next.(Model)
	if cmd != nil {
		t.Fatal("stale pump event spawned a second pump for the active operation")
	}
	if m.progress != sourceB || m.progressLabel != "update" {
		t.Fatalf("stale pump event changed active source=%p label=%q, want source=%p label=update", m.progress, m.progressLabel, sourceB)
	}
}

// TestStaleUpdateDoneKeepsOperationActiveThroughReload proves a superseded
// update completion cannot finish the operation early: progress and
// serialization stay active through the authoritative reload and only
// resolve when the fresh snapshot is accepted or fails.
// spec: session-interactions/cancel-or-stale-completion
// spec: tui-interactions/cancel-or-stale-completion
func TestStaleUpdateDoneKeepsOperationActiveThroughReload(t *testing.T) {
	m := progressTestModel(t)
	previousWarning := errors.New("previous update warning")
	warning := errors.New("stale update warning")
	m.recordOperationWarnings(operationUpdate, diagnosticUpdate, previousWarning)
	gen1 := m.beginRequest(requestSnapshot)
	m.syncing = true
	m.beginOperationProgress("update", gen1)

	// A newer snapshot request supersedes the update's reload before its
	// completion message arrives.
	m.beginRequest(requestSnapshot)

	next, cmd := m.Update(updateDoneMsg{generation: gen1, stage: session.UpdateStageMaterialization, warnings: []error{warning}})
	m = next.(Model)
	if !m.syncing {
		t.Fatal("superseded update completion finished the operation before its reload")
	}
	if m.progress == nil {
		t.Fatal("superseded update completion cleared phase observation before reload")
	}
	if m.operationPhase != string(pipeline.PhaseReload) {
		t.Fatalf("active operation phase = %q, want %q during superseding reload", m.operationPhase, pipeline.PhaseReload)
	}
	if len(m.warnings) != 1 || m.warnings[0] != previousWarning {
		t.Fatalf("stale completion changed operation warnings before assessment: %v", m.warnings)
	}
	if cmd == nil {
		t.Fatal("superseded update did not schedule an authoritative reload")
	}

	next, _ = m.Update(snapshotLoadedMsg{
		generation:      m.requests.Active(requestSnapshot),
		mergedCfg:       &config.Config{},
		driftAssessment: driftReady,
	})
	m = next.(Model)
	if m.syncing || m.progress != nil {
		t.Fatalf("accepted reload did not finish the operation: syncing %t progress %v", m.syncing, m.progress)
	}
	if len(m.warnings) != 1 || m.warnings[0] != warning {
		t.Fatalf("accepted reload did not replace prior warnings with the update warning: %v", m.warnings)
	}
	if m.toast != "Update complete with 1 warning(s)" {
		t.Fatalf("accepted reload toast = %q; want warning completion", m.toast)
	}
}

// TestStaleUpdateReloadFailureEndsOperation covers the failed reload branch:
// a superseded update whose authoritative reload cannot be verified ends the
// operation as a failure rather than leaving it running or claiming success.
func TestStaleUpdateReloadFailureEndsOperation(t *testing.T) {
	m := progressTestModel(t)
	pendingWarning := errors.New("update warning before failed reload")
	gen1 := m.beginRequest(requestSnapshot)
	m.syncing = true
	m.beginOperationProgress("update", gen1)
	m.beginRequest(requestSnapshot)

	next, _ := m.Update(updateDoneMsg{generation: gen1, stage: session.UpdateStageMaterialization, warnings: []error{pendingWarning}})
	m = next.(Model)

	m.errs = []error{errors.New("reload failed")}
	next, _ = m.Update(snapshotLoadedMsg{
		generation: m.requests.Active(requestSnapshot),
		// mergedCfg nil + errs → failed authoritative reload.
	})
	m = next.(Model)
	if m.syncing || m.progress != nil {
		t.Fatalf("failed reload left the operation running: syncing %t progress %v", m.syncing, m.progress)
	}
	if len(m.errs) == 0 {
		t.Fatal("failed reload dropped the diagnostic record")
	}
	if len(m.warnings) != 1 || !errors.Is(m.warnings[0], pendingWarning) {
		t.Fatalf("failed reload discarded the completed update warning: %v", m.warnings)
	}
	if strings.Contains(m.toast, "Update complete") {
		t.Fatalf("failed reload claimed success: %q", m.toast)
	}
}

// spec: tui-rendering/live-notifications-do-not-cover-detail-pane-content
func TestLiveNotificationStrip(t *testing.T) {
	for _, size := range [][2]int{{50, 12}, {80, 24}, {120, 34}} {
		resource := mkRow("notification-detail", withGlobal)
		resource.Artifact.Description = "DETAIL-PANE-CONTENT"
		m := modelWithSelectedRow(t, resource)
		next, _ := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m = next.(Model)
		for _, text := range []string{"alpha-note", "beta-note", "gamma-note", "delta-note"} {
			next, _ = m.Update(toastMsg{text: text, duration: time.Minute})
			m = next.(Model)
		}
		view := ansi.Strip(m.viewContent())
		lines := strings.Split(view, "\n")
		for _, text := range []string{"beta-note", "gamma-note", "delta-note"} {
			if !strings.Contains(view, text) {
				t.Fatalf("%dx%d view hides live notification %q:\n%s", size[0], size[1], text, view)
			}
		}
		if strings.Contains(view, "alpha-note") {
			t.Fatalf("%dx%d view exceeded the three-notification bound:\n%s", size[0], size[1], view)
		}
		if strings.Count(view, "delta-note") != 1 {
			t.Fatalf("%dx%d newest notification appeared more than once:\n%s", size[0], size[1], view)
		}
		if len(lines) < 5 || !strings.Contains(lines[1], "beta-note") || !strings.Contains(lines[2], "gamma-note") || !strings.Contains(lines[3], "delta-note") {
			t.Fatalf("%dx%d notifications did not get their own consecutive rows:\n%s", size[0], size[1], view)
		}
		body := strings.Join(lines[4:], "\n")
		if !strings.Contains(body, "Name:") || !strings.Contains(body, "notification-detail") ||
			!strings.Contains(body, "DETAIL-PANE-CONTENT") {
			t.Fatalf("%dx%d notification strip covered detail-pane content:\n%s", size[0], size[1], view)
		}
		if !strings.Contains(lines[len(lines)-1], "quit") || strings.Contains(lines[len(lines)-1], "delta-note") {
			t.Fatalf("%dx%d notification strip obscured or duplicated the footer:\n%s", size[0], size[1], view)
		}

		m.toastQueue[0].exp = time.Now().Add(-time.Second)
		next, cmd := m.Update(toastExpiredMsg{})
		m = next.(Model)
		view = ansi.Strip(m.viewContent())
		if strings.Contains(view, "beta-note") || !strings.Contains(view, "gamma-note") || !strings.Contains(view, "delta-note") {
			t.Fatalf("%dx%d expiry did not remove only the elapsed notification:\n%s", size[0], size[1], view)
		}
		if cmd == nil {
			t.Fatalf("%dx%d remaining notifications were not re-armed for expiry", size[0], size[1])
		}
	}
}

// spec: tui-rendering/live-notifications-do-not-cover-detail-pane-content
func TestLiveNotificationsKeepModalUnobscured(t *testing.T) {
	for _, size := range [][2]int{{50, 12}, {80, 24}, {120, 34}} {
		m := modelWithSelectedRow(t, mkRow("modal-resource", withGlobal))
		next, _ := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		next, _ = next.Update(keyPress('v'))
		before := ansi.Strip(next.View().Content)
		left, top := cellOf(t, before, "╭")
		right, bottom := cellOf(t, before, "╯")
		for _, word := range []string{"alpha ", "beta ", "gamma "} {
			next, _ = next.Update(toastMsg{text: strings.Repeat(word, size[0]/len(word)-1), duration: time.Minute})
		}
		oldRows := strings.Split(before, "\n")
		rows := strings.Split(ansi.Strip(next.View().Content), "\n")
		for y := top; y <= bottom; y++ {
			if got, want := ansi.Cut(rows[y], left, right+1), ansi.Cut(oldRows[y], left, right+1); got != want {
				t.Fatalf("%dx%d modal row %d changed under live notices: got %q, want %q", size[0], size[1], y, got, want)
			}
		}
	}
}

// TestToastStackExpiresOnTick proves stacked toasts expire independently on
// tea.Tick: the expired entry leaves the visible stack while newer entries
// remain and re-arm their own expiry.
func TestToastStackExpiresOnTick(t *testing.T) {
	m := progressTestModel(t)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = next.(Model)
	for _, text := range []string{"first", "second", "third"} {
		next, _ = m.Update(toastMsg{text: text, duration: time.Minute})
		m = next.(Model)
	}
	if len(m.toastQueue) != toastStackMax {
		t.Fatalf("visible stack = %d toasts, want %d", len(m.toastQueue), toastStackMax)
	}
	m.toastQueue[0].exp = time.Now().Add(-time.Second)
	next, cmd := m.Update(toastExpiredMsg{})
	m = next.(Model)
	view := m.viewContent()
	if strings.Contains(view, "first") {
		t.Fatalf("expired toast stayed visible:\n%s", view)
	}
	if !strings.Contains(view, "second") || !strings.Contains(view, "third") {
		t.Fatalf("live toasts were dropped with the expired one:\n%s", view)
	}
	if cmd == nil {
		t.Fatal("remaining toasts were not re-armed for expiry")
	}
}

// spec: tui-interactions/prerequisite-toggle-feedback-continues-after-notifications-expire
func TestPendingPrerequisiteToastsDrainWithoutDroppingExistingNotifications(t *testing.T) {
	m := progressTestModel(t)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = next.(Model)
	m.pushToast("existing notification", time.Minute)
	m.pendingPrerequisiteToasts = []string{"prerequisite one", "prerequisite two", "prerequisite three", "prerequisite four"}

	if cmd := m.showPendingPrerequisiteToasts(); cmd == nil {
		t.Fatal("showing prerequisite notes did not arm expiry")
	}
	texts := func() []string {
		out := make([]string, 0, len(m.visibleToasts()))
		for _, toast := range m.visibleToasts() {
			out = append(out, toast.text)
		}
		return out
	}
	if got := texts(); len(got) != toastStackMax || got[0] != "existing notification" || got[1] != "prerequisite one" || got[2] != "prerequisite two" {
		t.Fatalf("first visible batch = %v", got)
	}
	if len(m.pendingPrerequisiteToasts) != 2 || m.pendingPrerequisiteToasts[0] != "prerequisite three" || m.pendingPrerequisiteToasts[1] != "prerequisite four" {
		t.Fatalf("pending notes after first batch = %v", m.pendingPrerequisiteToasts)
	}

	m.toastQueue[0].exp = time.Now().Add(-time.Second)
	if cmd := m.expireToast(); cmd == nil {
		t.Fatal("remaining visible notifications were not re-armed")
	}
	if got := texts(); len(got) != toastStackMax || got[0] != "prerequisite one" || got[1] != "prerequisite two" || got[2] != "prerequisite three" {
		t.Fatalf("second visible batch = %v", got)
	}
	if len(m.pendingPrerequisiteToasts) != 1 || m.pendingPrerequisiteToasts[0] != "prerequisite four" {
		t.Fatalf("pending notes after one expiry = %v", m.pendingPrerequisiteToasts)
	}

	m.toastQueue[0].exp = time.Now().Add(-time.Second)
	if cmd := m.expireToast(); cmd == nil {
		t.Fatal("newly visible prerequisite did not receive an expiry")
	}
	got := texts()
	if len(got) != toastStackMax || got[0] != "prerequisite two" || got[1] != "prerequisite three" || got[2] != "prerequisite four" || len(m.pendingPrerequisiteToasts) != 0 {
		t.Fatalf("final visible batch = %v, pending=%v", got, m.pendingPrerequisiteToasts)
	}
}

func TestNotificationGrowthKeepsSelectedListRowVisible(t *testing.T) {
	m := progressTestModel(t)
	m.width, m.height, m.pane = 50, 12, paneList
	for i := range 12 {
		name := fmt.Sprintf("row-%02d", i)
		if i == 11 {
			name = "selected-row"
		}
		m.flatItems = append(m.flatItems, flatItem{Kind: flatArtifact, Row: mkRow(name, withGlobal), Depth: 1})
	}
	m.cursor = len(m.flatItems) - 1
	m.clampListOffset()
	listView := func() string {
		var lines []string
		listWidth, _ := paneWidths(m.width)
		for _, line := range strings.Split(m.viewContent(), "\n") {
			lines = append(lines, ansi.Strip(ansi.Cut(line, 0, listWidth)))
		}
		return strings.Join(lines, "\n")
	}
	if view := listView(); !strings.Contains(view, "selected-row") {
		t.Fatalf("setup did not show the selected row:\n%s", view)
	}
	for range toastStackMax {
		next, _ := m.Update(toastMsg{text: "notice", duration: time.Minute})
		m = next.(Model)
	}
	if view := listView(); !strings.Contains(view, "selected-row") {
		t.Fatalf("notification growth hid the selected list row:\n%s", view)
	}
}

func TestNotificationExpiryCancelsPendingListClick(t *testing.T) {
	model, _ := newFramePacedListModel(t, []string{"alpha", "beta", "gamma", "delta"})
	next, _ := model.inner.(Model).Update(toastMsg{text: "one-row strip", duration: time.Minute})
	model.inner = next
	view := ansi.Strip(model.View().Content)
	x, y := cellOf(t, view, "beta")
	if y != 3 {
		t.Fatalf("beta rendered at row %d, want row 3:\n%s", y, view)
	}
	model, _ = updateFramePaced(t, model, tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: y})
	inner := innerListModel(t, model)
	if got := inner.flatItems[inner.cursor].Row.Artifact.Name; got != "alpha" {
		t.Fatalf("press changed selection to %q before release", got)
	}
	inner.toastQueue[0].exp = time.Now().Add(-time.Second)
	inner.toastExp = time.Now().Add(-time.Second)
	model.inner = inner
	model, _ = updateFramePaced(t, model, toastExpiredMsg{})
	expiredView := ansi.Strip(model.View().Content)
	if !strings.Contains(strings.Split(expiredView, "\n")[y], "gamma") {
		t.Fatalf("same list cell no longer maps to gamma after expiry:\n%s", expiredView)
	}
	model, _ = updateFramePaced(t, model, tea.MouseReleaseMsg{Button: tea.MouseLeft, X: x, Y: y})
	inner = innerListModel(t, model)
	if inner.cursor != 0 || inner.pane != paneList {
		t.Fatalf("expired-strip click selected or activated another row: cursor=%d pane=%d", inner.cursor, inner.pane)
	}
}

func TestActivityLogUsesSafeHistoryAtNoticeBoundaries(t *testing.T) {
	homeFile := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(homeFile, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", homeFile)
	m := progressTestModel(t)
	m.homeDir = homeFile
	m.openViewSettingsModal()
	m.viewModal.original = viewSettings{GroupBy: axisStatus}
	m.viewSettings = viewSettings{GroupBy: axisSource}
	next, cmd := m.handleViewSettingsKey(keyNamed("enter"))
	m = next.(Model)
	if cmd == nil {
		t.Fatal("failed preference save did not produce its notice")
	}
	raw, ok := cmd().(toastMsg)
	if !ok || !strings.Contains(raw.text, "view preferences not saved:") {
		t.Fatalf("preference save returned notice %#v", raw)
	}
	next, _ = m.Update(raw)
	m = next.(Model)
	if m.toast != raw.text {
		t.Fatalf("preference error display changed from %q to %q", raw.text, m.toast)
	}
	if !strings.Contains(ansi.Strip(m.viewContent()), "view preferences not saved") ||
		strings.Contains(ansi.Strip(renderFooter(m)), "view preferences") {
		t.Fatal("preference save error did not stay in the notification strip")
	}
	next, _ = m.Update(keyPress('N'))
	m = next.(Model)
	view := ansi.Strip(m.viewContent())
	if !strings.Contains(view, "View preferences could not be saved") || strings.Contains(view, homeFile) {
		t.Fatalf("Activity / Sync Log retained the raw preference error:\n%s", view)
	}

	untrusted := "backend response https://alice:secret@example.test/path\x1b]52;c;c2VjcmV0=\x07"
	next, _ = m.Update(toastMsg{text: untrusted, duration: time.Minute})
	m = next.(Model)
	if m.toast != untrusted {
		t.Fatalf("notice display changed from %q to %q", untrusted, m.toast)
	}
	view = ansi.Strip(m.viewContent())
	for _, secret := range []string{"alice", "secret", "\x1b", "\x07"} {
		if strings.Contains(view, secret) {
			t.Fatalf("Activity / Sync Log retained untrusted payload %q:\n%s", secret, view)
		}
	}

	zeroWidth := strings.Repeat("\u0301", 2048)
	next, _ = m.Update(toastMsg{text: zeroWidth, duration: time.Minute})
	m = next.(Model)
	m.toastExp = time.Now().Add(-time.Second)
	for i := range m.toastQueue {
		m.toastQueue[i].exp = time.Now().Add(-time.Second)
	}
	next, _ = m.Update(toastExpiredMsg{})
	m = next.(Model)
	next, _ = m.Update(keyPress('G'))
	m = next.(Model)
	view = ansi.Strip(m.viewContent())
	if marks := strings.Count(view, "\u0301"); marks > 512 || !utf8.ValidString(view) {
		t.Fatalf("Activity / Sync Log retained %d zero-width marks or invalid UTF-8", marks)
	}
}
