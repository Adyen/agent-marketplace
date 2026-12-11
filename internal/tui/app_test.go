package tui

import (
	tea "charm.land/bubbletea/v2"
	"strings"
	"testing"
)

// spec: tui-mouse-navigation/detail-refresh-retains-a-wheel-scroll
func TestDetailMouseWheelClearsStickyBottom(t *testing.T) {
	m := NewModel(t.TempDir(), t.TempDir())
	m.width, m.height = 80, 12
	m.pane = paneDetail
	m.detailViewport = newTUIViewport(80, 11)
	content := strings.Repeat("detail line\n", 20)
	m.detailViewport.SetContent(content)
	m.detailViewport.GotoBottom()
	m.detailStickyBottom = true
	generation := m.beginRequest(requestDetail)

	scrolled, _ := m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	m = scrolled.(Model)
	offset := m.detailViewport.YOffset()
	if m.detailStickyBottom {
		t.Fatal("wheel-up left sticky-bottom enabled")
	}

	updated, _ := m.Update(detailContentMsg{
		generation: generation,
		content:    content,
		width:      m.previewWidth(),
		keepScroll: true,
	})
	gotModel := updated.(Model)
	got := gotModel.detailViewport.YOffset()
	if got != offset {
		t.Fatalf("detail refresh reset wheel scroll offset from %d to %d", offset, got)
	}
}
