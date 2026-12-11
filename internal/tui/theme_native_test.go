package tui

import (
	"testing"
)

func stubColorCapable(t *testing.T, capable bool) {
	t.Helper()
	previous := colorCapable
	colorCapable = func() bool { return capable }
	t.Cleanup(func() { colorCapable = previous })
}
