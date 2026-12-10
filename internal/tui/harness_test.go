package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/Adyen/agent-marketplace/internal/config"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// spec: session-interactions/save-selected-harnesses
// spec: tui-interactions/enter-saves-selected-harness-targets
func TestHarnessModalSwitchScopeToggleAndSaveProject(t *testing.T) {
	repoRoot := t.TempDir()
	configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(configPath, []byte("apiVersion: agent-marketplace/v4\nsources: {}\nresources: {}\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	m := NewModel(repoRoot, "/home")
	m.projectHarnesses = []string{"factory"}
	m.openHarnessModal()

	mi, cmd := m.Update(tea.KeyPressMsg{Code: 'p', Text: string('p')})
	m = mi.(Model)
	if cmd != nil {
		t.Fatalf("switching scope should not emit command")
	}
	mi, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = mi.(Model)
	if cmd != nil {
		t.Fatalf("moving cursor should not emit command")
	}
	mi, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	m = mi.(Model)
	if cmd != nil {
		t.Fatalf("toggling harness should not emit command")
	}
	mi, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = mi.(Model)
	if cmd == nil {
		t.Fatalf("saving harnesses should emit command")
	}
	msg := cmd()
	hw, ok := msg.(harnessWrittenMsg)
	if !ok {
		t.Fatalf("expected harnessWrittenMsg, got %T", msg)
	}
	if hw.err != nil {
		t.Fatalf("expected project harness save to succeed: %v", hw.err)
	}
	cfg, err := config.LoadConfigFromPath(configPath)
	if err != nil {
		t.Fatalf("load project config: %v", err)
	}
	if !reflect.DeepEqual(cfg.Harnesses, []string{"factory", "claude"}) {
		t.Fatalf("expected project harnesses [factory claude], got %#v", cfg.Harnesses)
	}
}
