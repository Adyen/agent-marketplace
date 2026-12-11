package tui

import (
	tea "charm.land/bubbletea/v2"
)

// ctrlCKey returns a tea.KeyPressMsg representing Ctrl+C.
func ctrlCKey() tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
}
