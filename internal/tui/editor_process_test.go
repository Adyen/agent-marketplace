package tui

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestEditorLifecycleHelper is a fake $EDITOR used by the editor-process
// lifecycle tests. It runs only as a re-executed test binary child.
//
//   - TUI_EDITOR_HELPER_EXIT=0: exit immediately and successfully.
//   - TUI_EDITOR_HELPER_MARKER=<path>: write a readiness marker, then block
//     forever (a fake blocking editor).
//   - TUI_EDITOR_HELPER_IGNORE_SIGNALS=1: ignore interrupt/termination before
//     blocking (an editor stuck in a prompt).
func TestEditorLifecycleHelper(t *testing.T) {
	if os.Getenv("TUI_EDITOR_HELPER") != "1" {
		return
	}
	if os.Getenv("TUI_EDITOR_HELPER_EXIT") == "0" {
		return
	}
	if marker := os.Getenv("TUI_EDITOR_HELPER_MARKER"); marker != "" {
		if os.Getenv("TUI_EDITOR_HELPER_IGNORE_SIGNALS") == "1" {
			ignoreEditorHelperSignals()
		}
		if err := os.WriteFile(marker, editorHelperMarkerContent(), 0o644); err != nil {
			_, _ = os.Stderr.WriteString(err.Error())
			os.Exit(2)
		}
		// Block "forever" with a timer loop: a bare select{} would trip the
		// Go deadlock detector ("all goroutines are asleep") and exit the
		// helper on its own instead of staying blocked.
		for {
			time.Sleep(time.Hour)
		}
	}
}

func editorHelperCmd(t *testing.T, env ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestEditorLifecycleHelper$")
	cmd.Env = append(os.Environ(), append([]string{"TUI_EDITOR_HELPER=1"}, env...)...)
	t.Cleanup(func() {
		if cmd.Process != nil && cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
		}
	})
	return cmd
}

func waitForEditorMarker(t *testing.T, marker string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("fake editor did not signal readiness")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
