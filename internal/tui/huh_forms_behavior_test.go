package tui

import (
	tea "charm.land/bubbletea/v2"
	"os"
	"path/filepath"
	"testing"
)

// spec: session-interactions/toggling-harness-targets-does-not-write
// spec: tui-interactions/scope-and-selection-without-write
func TestHarnessFormSpaceSelectsWithoutWriting(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	configPath := filepath.Join(tmpHome, ".agents", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatal(err)
	}
	original := []byte("apiVersion: agent-marketplace/v4\nharnesses:\n  - factory\nsources: {}\nresources: {}\n")
	if err := os.WriteFile(configPath, original, 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel("/repo", tmpHome)
	m.globalHarnesses = []string{"factory"}
	m.openHarnessModal()
	if m.harnessModal.form == nil {
		t.Fatal("harness modal must own a Huh form")
	}

	mi, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = mi.(Model)
	if cmd != nil {
		t.Fatal("cursor movement must not emit a write command")
	}
	mi, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	m = mi.(Model)
	if cmd != nil {
		t.Fatal("space selection must not emit a write command")
	}
	if !m.harnessModal.selected["claude"] {
		t.Fatalf("space should select claude in the form, got %#v", m.harnessModal.selected)
	}

	mi, cmd = m.Update(tea.KeyPressMsg{Code: 'p', Text: "p"})
	m = mi.(Model)
	if cmd != nil {
		t.Fatal("scope switch must not emit a write command")
	}
	if m.harnessModal.scope != harnessScopeProject {
		t.Fatal("'p' should switch the form to project scope")
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(original) {
		t.Fatalf("config written during form interaction:\n%s", data)
	}
}

// spec: session-interactions/cancel-or-stale-completion
// spec: tui-interactions/cancel-or-stale-completion
func TestHarnessFormEscCancelsWithoutWrite(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.globalHarnesses = []string{"factory"}
	m.openHarnessModal()
	mi, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = mi.(Model)
	if m.pane != paneList {
		t.Fatal("esc should cancel the harness form")
	}
	if cmd != nil {
		t.Fatal("cancel must not emit a write command")
	}
}
