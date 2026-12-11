package tui

import (
	"charm.land/bubbles/v2/key"
	"testing"
)

// spec: tui-interactions/install-from-source-is-refused-while-mutations-are-unavailable
func TestInstallSourceKeyAndMutationGuard(t *testing.T) {
	if !key.Matches(keyPress('i'), defaultKeyMap.InstallSource) {
		t.Fatal("i does not match the InstallSource binding")
	}
	for _, tc := range []struct {
		name   string
		mutate func(*Model)
	}{
		{name: "active operation", mutate: func(m *Model) { m.operations.Begin(operationMutation) }},
		{name: "invalid configuration", mutate: func(m *Model) { m.configInvalid = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewModel(t.TempDir(), t.TempDir())
			tc.mutate(&m)
			next, cmd := m.Update(keyPress('i'))
			got := next.(Model)
			if got.pane == paneInstallSource {
				t.Fatal("install source modal opened while mutations were unavailable")
			}
			if cmd == nil {
				t.Fatal("refusal did not explain why install source was unavailable")
			}
			msg := cmd()
			if _, ok := msg.(toastMsg); !ok {
				t.Fatalf("refusal command returned %T, want toastMsg", msg)
			}
		})
	}
}
