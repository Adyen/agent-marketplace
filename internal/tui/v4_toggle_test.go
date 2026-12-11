package tui

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"testing"
)

func assertNoConfigStaging(t *testing.T) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(os.Getenv("TMPDIR"), ".agent-marketplace-config-*"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("config staging residue: %v %v", matches, err)
	}
}

func findV4ToggleRow(t *testing.T, rows []row, name string) row {
	t.Helper()
	for _, candidate := range rows {
		if candidate.Artifact.Name == name && candidate.Artifact.Kind == ir.KindSkill {
			return candidate
		}
	}
	t.Fatalf("resource %q not found", name)
	return row{}
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
