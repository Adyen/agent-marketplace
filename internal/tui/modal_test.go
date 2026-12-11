package tui

import (
	tea "charm.land/bubbletea/v2"
	"testing"
)

// helperFlatCursorOnSkill returns a model with cursor on a known skill row.
func helperFlatCursorOnSkill(t *testing.T, r row) Model {
	t.Helper()
	m := NewModel("/repo", "/home")
	m.loading = false
	m.rows = []row{r}
	m.filteredRows = m.rows
	m.rebuildFlatItems()
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact {
			m.cursor = i
			return m
		}
	}
	t.Fatalf("no skill flatItem found")
	return m
}

// spec: tui-interactions/required-resources-and-machine-scope-local-boundaries-remain-enforced
func TestSpaceOnRequiredSkillShowsToastNotModal(t *testing.T) {
	r := mkRow("req-skill", withRequired, withProject)
	m := helperFlatCursorOnSkill(t, r)

	mi, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	m = mi.(Model)
	if m.pane == paneToggleModal {
		t.Fatalf("required skill must bypass modal, got pane=paneToggleModal")
	}
	// Cmd should emit a toast message.
	if cmd == nil {
		t.Fatalf("expected a toast cmd for required skill")
	}
	msg := cmd()
	toast, ok := msg.(toastMsg)
	if !ok {
		t.Fatalf("expected toastMsg, got %T", msg)
	}
	if toast.text != "required items cannot be toggled" {
		t.Fatalf("unexpected toast text: %q", toast.text)
	}
}
