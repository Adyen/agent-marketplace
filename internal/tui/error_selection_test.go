package tui

import (
	tea "charm.land/bubbletea/v2"
	"errors"
	"github.com/charmbracelet/x/ansi"
	"strings"
	"testing"
	"time"
)

func selectionErrorsModel(t testing.TB, width, height int, errs ...error) Model {
	t.Helper()
	m := NewModel(t.TempDir(), t.TempDir())
	m.width, m.height, m.loading = width, height, false
	m.driftAssessment = driftReady
	m.errs = errs
	next, _ := m.Update(keyPress('e'))
	m = next.(Model)
	if m.pane != paneErrors {
		t.Fatal("e did not open the errors screen")
	}
	return m
}

// spec: tui-mouse-navigation/forward-and-backward-drags-copy-wrapped-unicode-error-text
func TestErrorSelectionCopiesWrappedUnicode(t *testing.T) {
	unicodeErr := errors.New("alpha-中文字-😀-omega unicode wrap segment one segment two segment three tailend")
	for _, direction := range []string{"forward", "backward"} {
		t.Run(direction, func(t *testing.T) {
			m := selectionErrorsModel(t, 60, 24, unicodeErr)
			snap := selSnap(m)
			x0, y0, x1, y1 := 2, 2, 59, 3
			if direction == "backward" {
				x0, y0, x1, y1 = 20, 3, 2, 2
			}
			got, cmd := selDrag(t, m, snap, x0, y0, x1, y1)
			want := "alpha-中文字-😀-omega unicode wrap segment one segment two\nsegment three tailend"
			text := clipboardText(t, cmd)
			if text != want {
				t.Fatalf("copied %q, want %q", text, want)
			}
			if strings.Contains(text, "\x1b") || strings.ContainsRune(text, '\x00') {
				t.Fatalf("copied text contains control content %q", text)
			}
			if !got.previewSel.copied {
				t.Fatal("release did not leave a copied selection highlight")
			}
			lo, hi := highlightCols(t, got.View().Content, 2)
			if lo != 2 || hi != 60 {
				t.Fatalf("highlight covers columns [%d,%d), want [2,60)", lo, hi)
			}
		})
	}

	t.Run("out-of-body drag clips to the errors body", func(t *testing.T) {
		m := selectionErrorsModel(t, 60, 24, errors.New("first-clip-line"), errors.New("second-clip-line"))
		snap := selSnap(m)
		_, cmd := selDrag(t, m, snap, 0, 0, 90, 40)
		want := "Errors (2)\n\n" +
			"• first-clip-line\n" +
			"  → Run `agent-marketplace sync --check` in this workspace\n" +
			"for details. Fix the reported issue, then press `r` in the\n" +
			"resource list to reload.\n" +
			"• second-clip-line\n" +
			"  → Run `agent-marketplace sync --check` in this workspace\n" +
			"for details. Fix the reported issue, then press `r` in the\n" +
			"resource list to reload.\n\n" +
			"Press esc to close"
		if got := clipboardText(t, cmd); got != want {
			t.Fatalf("clipped drag copied %q, want %q", got, want)
		}
	})
}

// spec: tui-mouse-navigation/scrolling-and-view-changes-cancel-error-screen-selection-and-preserve-exits
func TestErrorSelectionDropsOnReplacedDiagnostics(t *testing.T) {
	m := selectionErrorsModel(t, 80, 24, errors.New("original-diagnostic"))
	m.errorsViewport.SetContent(renderErrors(m))
	model := newFramePacedModel(m)
	model.View()
	var cmd tea.Cmd
	for _, ev := range []tea.Msg{selClick(2, 2), selMotion(14, 2), selRelease(14, 2)} {
		model, cmd = updateFramePaced(t, model, ev)
	}
	if cmd == nil {
		t.Fatal("errors drag did not copy")
	}
	if inner := model.inner.(Model); !inner.previewSel.copied || !inner.previewSel.active {
		t.Fatalf("drag left selection %+v", inner.previewSel)
	}
	inner := model.inner.(Model)
	inner.errs = []error{errors.New("replacement-diagnostic")}
	model.inner = inner
	model.refresh(time.Now())
	model, cmd = updateFramePaced(t, model, selRelease(14, 2))
	if cmd != nil {
		t.Fatalf("release after replacement scheduled %v", cmd)
	}
	if inner := model.inner.(Model); inner.previewSel.active {
		t.Fatal("selection survived diagnostic replacement")
	}
	if strings.Contains(model.View().Content, "\x1b[7m") {
		t.Fatal("stale highlight remains after diagnostic replacement")
	}
	if !strings.Contains(ansi.Strip(model.View().Content), "replacement-diagnostic") {
		t.Fatal("replacement diagnostics did not render")
	}
}
