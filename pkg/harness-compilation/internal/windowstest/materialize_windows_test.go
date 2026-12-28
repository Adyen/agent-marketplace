package windowstest

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
)

// spec: harness-compilation/windows-sdk-writes-and-updates-artifacts-without-pruning
func TestWindowsSDKMaterializeWithoutPruning(t *testing.T) {
	result := compileFixture(t)
	root := t.TempDir()
	artifact := filepath.Join(root, filepath.FromSlash(skillPath))
	unmanaged := filepath.Join(root, "keep.txt")
	writeFixture(t, unmanaged, "unmanaged bytes")
	if _, err := hcc.Materialize(result, root); err != nil {
		t.Fatalf("write new artifact: %v", err)
	}
	assertFixture(t, artifact, skillDoc)
	writeFixture(t, artifact, "old bytes")
	if _, err := hcc.Materialize(result, root, hcc.WithWriteMode(hcc.WriteModeOverwrite)); err != nil {
		t.Fatalf("overwrite artifact: %v", err)
	}
	assertFixture(t, artifact, skillDoc)
	assertFixture(t, unmanaged, "unmanaged bytes")
	assertNoStage(t, root)
}

// spec: harness-compilation/windows-sdk-refuses-a-replaced-artifact-observed-before-publication
func TestWindowsSDKMaterializeRefusesReplacedDestination(t *testing.T) {
	result := compileFixture(t)
	root := t.TempDir()
	if _, err := hcc.Materialize(result, root); err != nil {
		t.Fatalf("write original artifact: %v", err)
	}
	artifact := filepath.Join(root, filepath.FromSlash(skillPath))
	const originalBytes = "original-bytes"
	const replacementBytes = "replaced-bytes"
	writeFixture(t, artifact, originalBytes)
	originalInfo, err := os.Stat(artifact)
	if err != nil {
		t.Fatal(err)
	}
	retained := filepath.Join(t.TempDir(), "retained.md")
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	swapped := false
	slog.SetDefault(slog.New(stageObserver{
		Handler: slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}),
		onStage: func() {
			if swapped {
				return
			}
			swapped = true
			if err := os.Rename(artifact, retained); err != nil {
				t.Fatal(err)
			}
			writeFixture(t, artifact, replacementBytes)
			if err := os.Chtimes(artifact, originalInfo.ModTime(), originalInfo.ModTime()); err != nil {
				t.Fatal(err)
			}
		},
	}))
	_, err = hcc.Materialize(result, root, hcc.WithWriteMode(hcc.WriteModeOverwrite))
	if !swapped || !errors.Is(err, fsboundary.ErrGenerationConflict) {
		t.Fatalf("swapped=%v; materialize error = %v, want generation conflict", swapped, err)
	}
	assertFixture(t, artifact, replacementBytes)
	assertFixture(t, retained, originalBytes)
	assertNoStage(t, root)
}

type stageObserver struct {
	slog.Handler
	onStage func()
}

func (o stageObserver) Handle(ctx context.Context, r slog.Record) error {
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "phase" && a.Value.String() == "sdk-staged" {
			o.onStage()
			return false
		}
		return true
	})
	return o.Handler.Handle(ctx, r)
}

func writeFixture(t *testing.T, path, value string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertFixture(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("%s = %q, %v; want %q", path, got, err, want)
	}
}

func assertNoStage(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".tmp-") {
			t.Errorf("unexpected staging directory: %s", entry.Name())
		}
	}
}
