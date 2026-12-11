package tui

import (
	tea "charm.land/bubbletea/v2"
	"testing"
)

func ctrlKKey() tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl}
}

// readyPaletteModel returns a loaded model eligible for guarded actions.
func readyPaletteModel() Model {
	m := newTestModel()
	m.loading = false
	return m
}

func openPaletteFor(t *testing.T, m Model) Model {
	t.Helper()
	mi, _ := m.Update(ctrlKKey())
	m = mi.(Model)
	if !m.palette.open {
		t.Fatalf("ctrl+k should open the command palette")
	}
	return m
}

func typePaletteQuery(t *testing.T, m Model, query string) Model {
	t.Helper()
	for _, r := range query {
		mi, _ := m.Update(keyPress(r))
		m = mi.(Model)
	}
	return m
}

func submitPalette(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	mi, cmd := m.Update(keyNamed("enter"))
	return mi.(Model), cmd
}

func paletteHasAction(m Model, id paletteActionID) bool {
	for _, match := range m.palette.matches {
		if match.action.id == id {
			return true
		}
	}
	return false
}

// spec: tui-feedback/state-changes-after-opening
func TestPaletteSubmitReevaluatesEligibility(t *testing.T) {
	m := openPaletteFor(t, readyPaletteModel())
	m = typePaletteQuery(t, m, "sync")
	if !paletteHasAction(m, actionSync) {
		t.Fatalf("sync should be listed while eligible")
	}
	// State changes while the palette is open: config becomes invalid.
	m.configInvalid = true
	m, _ = submitPalette(t, m)
	if m.syncing {
		t.Fatalf("stale palette eligibility must not start a sync")
	}
	if !m.palette.open {
		t.Fatalf("rejecting a stale action should keep the palette open")
	}
	if paletteHasAction(m, actionSync) {
		t.Fatalf("the now-ineligible sync action must drop out of the matches")
	}
}

// spec: tui-navigation/j-and-k-remain-query-text
func TestPaletteJKRemainQueryText(t *testing.T) {
	for _, character := range []rune{'j', 'k'} {
		t.Run(string(character), func(t *testing.T) {
			m := openPaletteFor(t, readyPaletteModel())
			m = typePaletteQuery(t, m, "a")
			if len(m.palette.matches) < 2 {
				t.Fatalf("query fixture has %d matches, want several", len(m.palette.matches))
			}
			m.palette.cursor = 1

			updated, _ := m.Update(keyPress(character))
			m = updated.(Model)
			if got, want := m.palette.input.Value(), "a"+string(character); got != want {
				t.Fatalf("typed %q palette query = %q, want %q", character, got, want)
			}
			if !m.palette.open || m.pane != paneList || m.syncing || m.operations.Active != nil {
				t.Fatalf("typed %q dispatched an action: pane=%v syncing=%t active=%v", character, m.pane, m.syncing, m.operations.Active)
			}
		})
	}
}
