package tui

import (
	"io"
	"log/slog"
)

func benchDiscardLogs() func() {
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	old := slog.Default()
	slog.SetDefault(discard)
	return func() { slog.SetDefault(old) }
}
