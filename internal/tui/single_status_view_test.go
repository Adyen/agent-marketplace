package tui

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"context"
	"github.com/charmbracelet/x/ansi"
	"strings"
	"testing"
)

// spec: tui-navigation/single-status-list-at-minimum-size
func TestSingleStatusReclaimsTabRowAtMinimumSize(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.width, m.height = 50, 12
	m.rows = []row{mkRow("a", withProject, withRegistry("t.git", "team"))}
	m.recomputeView()

	if got := m.listVisibleHeight(); got != 10 {
		t.Fatalf("listVisibleHeight at 50x12 = %d, want 10 (tab row reclaimed)", got)
	}
	screen := ansi.Strip(m.viewContent())
	if lines := strings.Count(screen, "\n") + 1; lines > 12 {
		t.Fatalf("50x12 screen overflowed: %d lines:\n%s", lines, screen)
	}
}

// spec: tui-navigation/former-tab-keys-leave-list-state-unchanged
func TestSingleStatusModalTabKeepsNativeFieldFocus(t *testing.T) {
	m := newTestModel()
	m.loading = false
	m.width, m.height = 80, 24
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact {
			m.cursor = i
			break
		}
	}
	mi, _ := m.Update(keyNamed("space"))
	m = mi.(Model)
	if m.pane != paneToggleModal {
		t.Fatalf("space did not open the toggle modal, pane=%v", m.pane)
	}
	before := m.flatItems
	for _, key := range []tea.KeyPressMsg{keyNamed("tab"), keyNamed("shift+tab"), keyNamed("tab")} {
		mi, _ = m.Update(key)
		m = mi.(Model)
		if m.pane != paneToggleModal {
			t.Fatalf("key %v left the modal pane: %v", key.Code, m.pane)
		}
		if m.toggleForm == nil || m.toggleForm.State != huh.StateNormal {
			t.Fatalf("key %v must stay inside the running native form", key.Code)
		}
		if m.operations.Active != nil {
			t.Fatalf("key %v dispatched a mutation without an explicit submit", key.Code)
		}
	}
	if len(m.flatItems) != len(before) {
		t.Fatalf("modal Tab navigation changed the resource list")
	}
}

// spec: tui-feedback/detail-browse-span-has-no-tab-attribute
func TestSingleStatusDetailBrowseSpanHasNoTabAttr(t *testing.T) {
	e := newTestSpanExporter(t)
	ctx, tel := setupTuiTelemetry(t, e)
	defer func() { _ = tel.Shutdown(context.Background()) }()

	m := NewModel("/repo", "/home")
	m.ctx = ctx
	m.rows = []row{mkRow("audit", withProject, withRegistry("t.git", "team"))}
	m.width, m.height = 80, 24
	m.recomputeView()
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact {
			m.cursor = i
			break
		}
	}
	mi, _ := m.Update(keyNamed("enter"))
	m = mi.(Model)

	if err := tel.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	for _, s := range e.spansNamed("agent_marketplace.tui.action") {
		if attrValue(s.Attributes, "action") != "browse" || attrValue(s.Attributes, "view") != "detail" {
			continue
		}
		if attrValue(s.Attributes, "resource.kind") != "skill" {
			t.Fatalf("browse detail span lost resource.kind: %v", s.Attributes)
		}
		for _, a := range s.Attributes {
			if a.Key == "tab" {
				t.Fatalf("browse detail span still carries obsolete tab attribute %q", a.Value.GetStringValue())
			}
		}
		return
	}
	t.Fatalf("no browse detail span emitted")
}

// spec: tui-navigation/browse-inspect-search-fold-and-scroll-in-one-view
// spec: session-navigation/status-grouped-resource-order-and-filtering
// spec: session-navigation/local-search-applies-immediately
func TestSingleStatusBrowseSearchFoldScroll(t *testing.T) {
	m := NewModel("/repo", "/home")
	var rows []row
	for _, name := range []string{"a1", "a2", "a3", "a4", "a5", "a6", "a7", "a8", "a9", "aa", "ab", "ac"} {
		rows = append(rows, mkRow(name, withProject, withRegistry("t.git", "team")))
	}
	rows = append(rows, mkRow("needle", withAvailable, withRegistry("t.git", "team")))
	m.rows = rows
	m.width, m.height = 50, 12
	m.recomputeView()

	mi, _ := m.Update(keyPress('G'))
	m = mi.(Model)
	last := m.flatItems[len(m.flatItems)-1]
	if last.Kind != flatArtifact || last.Row.Artifact.Name != "needle" {
		t.Fatalf("bottom row = %v, want needle row", last)
	}
	if m.cursor != len(m.flatItems)-1 {
		t.Fatalf("G did not reach the last row: cursor %d", m.cursor)
	}

	mi, _ = m.Update(keyPress('/'))
	m = mi.(Model)
	for _, r := range "needle" {
		mi, _ = m.Update(keyPress(r))
		m = mi.(Model)
	}
	mi, _ = m.Update(keyNamed("enter"))
	m = mi.(Model)
	if got := artifactNames(m.flatItems); len(got) != 1 || got[0] != "needle" {
		t.Fatalf("search results = %v, want [needle]", got)
	}

	mi, _ = m.Update(keyNamed("esc"))
	m = mi.(Model)
	m.cursor = 0
	mi, _ = m.Update(keyPress('z'))
	m = mi.(Model)
	mi, _ = m.Update(keyPress('a'))
	m = mi.(Model)
	first := m.flatItems[0]
	if first.Kind != flatSection || first.SectionPath != "status:enabled" || !first.Collapsed {
		t.Fatalf("za should fold status:enabled in place, got %+v", first)
	}
	if artifactNames(m.flatItems)[0] != "needle" {
		t.Fatalf("folding must not disturb other sections: %v", artifactNames(m.flatItems))
	}
}
