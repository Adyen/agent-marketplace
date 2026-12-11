package tui

import (
	tea "charm.land/bubbletea/v2"
	"fmt"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/charmbracelet/x/ansi"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func marketplaceBundleModel(t *testing.T, dir string, width int) Model {
	t.Helper()
	m := modelWithSelectedRow(t, installedMarketplaceRow(ir.KindSkill, "grill", dir))
	m.width = width
	m.height = 16
	m, cmd := enterDetail(t, m)
	if m.bundle == nil {
		t.Fatalf("bundle did not open; viewport:\n%s", ansi.Strip(m.detailViewport.View()))
	}
	if cmd == nil {
		t.Fatal("enter did not schedule a primary preview")
	}
	updated, _ := m.Update(cmd().(detailContentMsg))
	return updated.(Model)
}

// spec: tui-mouse-navigation/long-bundle-labels-do-not-displace-selectable-preview-text
func TestMarketplaceFullViewLongRootKeepsPreviewSelectable(t *testing.T) {
	primary := "alpha 日本語 beta"
	for _, width := range []int{50, 80} {
		for _, rootLen := range []int{70, 8} {
			t.Run(fmt.Sprintf("width%d-root%d", width, rootLen), func(t *testing.T) {
				dir := filepath.Join(t.TempDir(), strings.Repeat("r", rootLen))
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# Grill\n\n"+primary), 0o644); err != nil {
					t.Fatal(err)
				}
				m := marketplaceBundleModel(t, dir, width)
				listWidth, _ := paneWidths(width)
				tree := renderBundleTree(m, listWidth, max(1, m.height-1))
				for i, line := range strings.Split(tree, "\n") {
					if got := ansi.StringWidth(line); got > listWidth {
						t.Fatalf("tree row %d is %d columns wide, exceeds allocated %d: %q", i, got, listWidth, line)
					}
				}
				frame := ansi.Strip(m.View().Content)
				x0, y0 := cellOf(t, frame, "alpha")
				if x0 != listWidth+2 {
					t.Fatalf("preview text begins at column %d, want %d (allocated %d + margin); frame:\n%s", x0, listWidth+2, listWidth, frame)
				}

				model := newFramePacedModel(m)
				model.View()
				var cmd tea.Cmd
				for _, ev := range []tea.MouseMsg{selClick(x0, y0), selMotion(x0+11, y0), selRelease(x0+11, y0)} {
					model, cmd = updateFramePaced(t, model, ev)
				}
				if got := clipboardText(t, cmd); got != "alpha 日本語" {
					t.Fatalf("copied %q, want %q (tree text must not leak)", got, "alpha 日本語")
				}
				inner := innerListModel(t, model)
				if !inner.previewSel.copied {
					t.Fatal("release did not leave a copied selection")
				}
				lo, hi := highlightCols(t, model.View().Content, y0)
				if lo != x0 || hi != x0+12 {
					t.Fatalf("highlight covers [%d,%d), want [%d,%d)", lo, hi, x0, x0+12)
				}
			})
		}
	}
}
