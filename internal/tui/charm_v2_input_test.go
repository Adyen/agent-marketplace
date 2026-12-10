package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/Adyen/agent-marketplace/internal/config"
	"testing"
)

// v2KeyPress builds a v2 key press for a printable rune.
func v2KeyPress(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: r, Text: string(r)}
}

func v2Enter() tea.KeyPressMsg { return tea.KeyPressMsg{Code: tea.KeyEnter} }

func asModel(t *testing.T, tm tea.Model) Model {
	t.Helper()
	m, ok := tm.(Model)
	if !ok {
		t.Fatalf("Update returned %T, want Model", tm)
	}
	return m
}

// spec: session-navigation/remote-marketplace-search-is-debounced
// spec: tui-navigation/paste-in-search
func TestV2BracketedPasteSchedulesRemoteSearchDebounce(t *testing.T) {
	m := newTestModel()
	m.mergedCfg = &config.Config{Marketplaces: []config.MarketplaceEntry{{URL: "https://market.example", InstanceID: "market"}}}
	m = asModel(t, mustUpdate(m.Update(v2KeyPress('/'))))

	m = asModel(t, mustUpdate(m.Update(tea.PasteMsg{Content: "audit"})))
	if m.requests.Active(requestDiscovery) == 0 {
		t.Fatalf("pasted query must begin a debounced remote discovery request")
	}
	if !m.discoveryLoading {
		t.Fatalf("remote search debounce must mark discovery loading")
	}
}

func mustUpdate(tm tea.Model, _ tea.Cmd) tea.Model { return tm }
