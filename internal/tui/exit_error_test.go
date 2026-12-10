package tui

import (
	tea "charm.land/bubbletea/v2"
	"errors"
	"strings"
	"testing"
)

// spec: tui-rendering/error-after-entering-alternate-screen
func TestFinishTUIRunSanitizesReturnedProgramError(t *testing.T) {
	renderer := errors.New("cancel reader /dev/tty\x1b[2J failed")
	err := finishTUIRun(nil, renderer)
	if !errors.Is(err, renderer) {
		t.Fatalf("returned program error lost identity: %v", err)
	}
	if strings.ContainsRune(err.Error(), '\x1b') {
		t.Fatalf("returned program error carried CSI bytes: %q", err.Error())
	}

	// tea sentinel identity must survive sanitization for callers that
	// branch on errors.Is(err, tea.ErrProgramKilled).
	killed := finishTUIRun(nil, tea.ErrProgramKilled)
	if !errors.Is(killed, tea.ErrProgramKilled) {
		t.Fatalf("tea.ErrProgramKilled identity lost: %v", killed)
	}
}
