package tui

import (
	tea "charm.land/bubbletea/v2"
	"testing"
)

// cmdProducesQuitMsg calls cmd (if non-nil) and reports whether the
// resulting message is a tea.QuitMsg.
func cmdProducesQuitMsg(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

// spec: session-interactions/confirmation-retains-all-user-choices
func TestConfirmNoQuitsImmediatelyAndClearsQuitAfterSync(t *testing.T) {
	m := newTestModel()
	m.pane = paneConfirm
	m.quitAfterSync = true // stale from a previous confirm cycle

	updated, cmd := m.Update(keyPress('n'))
	got := updated.(Model)

	if got.quitAfterSync {
		t.Fatalf("ConfirmNo should clear quitAfterSync")
	}
	if !cmdProducesQuitMsg(cmd) {
		t.Fatalf("ConfirmNo should emit tea.Quit")
	}
}

// spec: session-interactions/guarded-submission
// spec: tui-interactions/guarded-submission
func TestConfirmYesWhileSyncingDoesNotStartSecondSync(t *testing.T) {
	m := newTestModel()
	m.pane = paneConfirm
	m.syncing = true // already syncing

	updated, cmd := m.Update(keyPress('y'))
	got := updated.(Model)

	if got.pane != paneList {
		t.Fatalf("ConfirmYes while syncing should return to paneList, got %v", got.pane)
	}
	if cmd != nil {
		t.Fatalf("ConfirmYes while syncing should return nil cmd (no second sync)")
	}
}
