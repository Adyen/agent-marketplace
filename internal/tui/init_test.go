package tui

import (
	"charm.land/lipgloss/v2/compat"
	"github.com/Adyen/agent-marketplace/internal/testutil"
	"log/slog"
	"os"
	"testing"
)

// TestMain silences the first-run init modal for every test in the tui
// package by default. Tests that specifically exercise init behavior
// (below) flip testSkipInitModal off for the duration of their assertion.
func TestMain(m *testing.M) {
	// Keep DefaultCache() and other home-relative writes off the developer's
	// real home directory.
	_, cleanupHome, err := testutil.IsolatedHome()
	if err != nil {
		panic(err)
	}
	testSkipInitModal = true
	compat.HasDarkBackground = true
	// Keep view-preference reads off the developer's real XDG state tree even
	// for tests that never think about preferences.
	xdg, err := os.MkdirTemp("", "am-tui-test-state")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("XDG_STATE_HOME", xdg); err != nil {
		panic(err)
	}
	// The runtime allowlist is now derived from effective configuration
	// layers. TUI tests use example.com URLs with no allowlist configured
	// (permitting all) unless they explicitly declare one.
	code := m.Run()
	// os.Exit skips deferred cleanup, so remove the task-created state root
	// explicitly.
	_ = os.RemoveAll(xdg)
	if err := cleanupHome(); err != nil {
		slog.Error("cleanup isolated test home", "err", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}
