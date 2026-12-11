package tui

import (
	tea "charm.land/bubbletea/v2"
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"strings"
	"testing"
	"time"
)

func selectionListModel(t testing.TB, r row) Model {
	t.Helper()
	m := modelWithSelectedRow(t, r)
	m.width, m.height = 80, 24
	m.driftAssessment = driftReady
	return m
}

func selSnap(m Model) previewSelectionView {
	return m.previewSelectionSnapshot(m.View().Content)
}

func selSend(t testing.TB, m Model, snap previewSelectionView, msg tea.MouseMsg) (Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(previewSelectionMouseMsg{msg: msg, snap: snap})
	return next.(Model), cmd
}

func selClick(x, y int) tea.MouseMsg { return tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: y} }

func selMotion(x, y int) tea.MouseMsg { return tea.MouseMotionMsg{Button: tea.MouseLeft, X: x, Y: y} }

func selRelease(x, y int) tea.MouseMsg { return tea.MouseReleaseMsg{Button: tea.MouseLeft, X: x, Y: y} }

func selDrag(t testing.TB, m Model, snap previewSelectionView, x0, y0, x1, y1 int) (Model, tea.Cmd) {
	t.Helper()
	m, cmd := selSend(t, m, snap, selClick(x0, y0))
	if cmd != nil {
		t.Fatalf("press at (%d,%d) scheduled %v", x0, y0, cmd)
	}
	m, cmd = selSend(t, m, snap, selMotion(x1, y1))
	if cmd != nil {
		t.Fatalf("motion scheduled %v", cmd)
	}
	return selSend(t, m, snap, selRelease(x1, y1))
}

func clipboardText(t testing.TB, cmd tea.Cmd) string {
	t.Helper()
	if cmd == nil {
		return ""
	}
	msg := cmd()
	return fmt.Sprintf("%s", msg)
}

func highlightCols(t testing.TB, view string, row int) (start, end int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	if row < 0 || row >= len(lines) {
		t.Fatalf("row %d out of %d view lines", row, len(lines))
	}
	line := lines[row]
	open := strings.Index(line, "\x1b[7m")
	close := strings.LastIndex(line, "\x1b[27m")
	if open < 0 || close < 0 || close < open {
		t.Fatalf("row %d has no reverse-video highlight: %q", row, line)
	}
	start = ansi.StringWidth(ansi.Strip(line[:open]))
	end = ansi.StringWidth(ansi.Strip(line[:close]))
	return start, end
}

func cellOf(t testing.TB, view, sub string) (x, y int) {
	t.Helper()
	for i, line := range strings.Split(view, "\n") {
		if idx := strings.Index(ansi.Strip(line), sub); idx >= 0 {
			return ansi.StringWidth(ansi.Strip(line)[:idx]), i
		}
	}
	t.Fatalf("view does not contain %q:\n%s", sub, view)
	return 0, 0
}

// spec: tui-mouse-navigation/forward-and-backward-drags-copy-displayed-unicode-text
func TestPreviewSelectionCopiesOverviewDetail(t *testing.T) {
	r := mkRow("overview-skill", withGlobal)
	r.Artifact.Description = "UNIQUE-OVERVIEW-TEXT-9"
	m := selectionListModel(t, r)
	view := ansi.Strip(m.View().Content)
	x0, y0 := cellOf(t, view, "UNIQUE-OVERVIEW-TEXT-9")
	snap := selSnap(m)
	got, cmd := selDrag(t, m, snap, x0+8, y0, x0, y0)
	if text := clipboardText(t, cmd); text != "UNIQUE-OV" {
		t.Fatalf("copied %q, want %q", text, "UNIQUE-OV")
	}
	if !got.previewSel.copied {
		t.Fatal("overview release did not leave a copied selection")
	}
	if lo, hi := highlightCols(t, got.View().Content, y0); lo != x0 || hi != x0+9 {
		t.Fatalf("overview highlight covers [%d,%d), want [%d,%d)", lo, hi, x0, x0+9)
	}
}

// spec: tui-mouse-navigation/selection-remains-safe-across-view-changes-and-exits
func TestFramePacedSelectionUsesPresentedFrame(t *testing.T) {
	model, clock := newFramePacedListModel(t, []string{"stale-frame-resource", "hidden-resource"})
	model.View()
	clock.now = clock.now.Add(time.Millisecond)
	model, _ = updateFramePaced(t, model, tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: 2, Y: 3})
	if !model.framePending {
		t.Fatal("fixture did not leave a pending paced frame")
	}
	if inner := innerListModel(t, model); inner.cursor != 1 {
		t.Fatalf("inner cursor = %d, want 1", inner.cursor)
	}
	x, y := cellOf(t, ansi.Strip(model.View().Content), "selected detail stale-frame-resource")
	var cmd tea.Cmd
	for _, ev := range []tea.Msg{
		selClick(x+4, y), selMotion(x+10, y), selRelease(x+10, y),
	} {
		model, cmd = updateFramePaced(t, model, ev)
		if cmd != nil {
			t.Fatalf("stale-frame gesture scheduled %v", cmd)
		}
	}
	if inner := innerListModel(t, model); inner.previewSel.copied || inner.previewSel.active {
		t.Fatalf("hidden-resource press left selection state %+v", inner.previewSel)
	}
}
