package tui

import (
	"testing"
)

// TestModalFormsBindModelTheme verifies modal Huh forms render through the
// model's semantic light/dark theme rather than a fixed base theme: the same
// form built under a dark and a light model theme must render differently
// because the text role adapts to the reported terminal background.
// spec: tui-rendering/colorless-and-narrow-rendering
func TestModalFormsBindModelTheme(t *testing.T) {
	render := func(isDark bool) string {
		m := NewModel(t.TempDir(), t.TempDir())
		m.isDark = isDark
		m.theme = newTheme(isDark)
		m.buildSyncQuitForm()
		return m.syncQuitForm.View()
	}
	if render(true) == render(false) {
		t.Fatal("modal form rendering ignored the model's light/dark semantic theme")
	}
}
