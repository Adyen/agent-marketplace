package tui

import (
	"os"
	"path/filepath"
	"testing"
)

// isolatedPrefsHome points XDG_STATE_HOME at a fresh temp dir and returns a
// fresh home dir so preference tests never touch developer state.
func isolatedPrefsHome(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", filepath.Join(t.TempDir(), "state"))
	return t.TempDir()
}

func prefsFile(t *testing.T) string {
	t.Helper()
	root := os.Getenv("XDG_STATE_HOME")
	if root == "" {
		t.Fatalf("test must isolate XDG_STATE_HOME")
	}
	return filepath.Join(root, "agent-marketplace", "tui.json")
}

func newViewModel(t *testing.T, rows []row) Model {
	t.Helper()
	home := isolatedPrefsHome(t)
	m := NewModel("/repo", home)
	m.loading = false
	m.width, m.height = 80, 24
	m.rows = rows
	m.filteredRows = m.rows
	m.recomputeView()
	return m
}

// spec: tui-feedback/help-and-palette-reflect-section-context
func TestFormerTabKeysInactiveUnderGroupings(t *testing.T) {
	for _, combo := range []viewSettings{
		{GroupBy: axisStatus, ThenBy: axisNone},
		{GroupBy: axisSource, ThenBy: axisKind},
		{GroupBy: axisKind, ThenBy: axisSource},
	} {
		m := newViewModel(t, groupingTestRows())
		m.viewSettings = combo
		m.recomputeView()
		before := len(m.flatItems)
		cursor := m.cursor
		for _, k := range []string{"1", "2", "3", "tab", "shift+tab"} {
			mi, _ := m.Update(keyNamed(k))
			m = mi.(Model)
		}
		if len(m.flatItems) != before || m.cursor != cursor {
			t.Fatalf("%v: former tab keys mutated list state", combo)
		}
		if m.pane != paneList {
			t.Fatalf("%v: former tab keys left pane=%v", combo, m.pane)
		}
	}
}

// spec: tui-startup/missing-invalid-unreadable-and-failed-save-preference-files
func TestViewSettingsUnchangedAcceptWritesNothing(t *testing.T) {
	m := newViewModel(t, groupingTestRows())
	mi, _ := m.Update(keyPress('v'))
	m = mi.(Model)
	mi, _ = m.Update(keyNamed("enter")) // accept without changing anything
	if mi.(Model).pane != paneList {
		t.Fatalf("accept must close the modal")
	}
	if _, err := os.Stat(prefsFile(t)); !os.IsNotExist(err) {
		t.Fatalf("unchanged acceptance must write nothing")
	}
}
