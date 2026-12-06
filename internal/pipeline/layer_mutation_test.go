package pipeline

import (
	"context"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"os"
	"strings"
	"testing"
)

func assertNoStagingResidue(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".agent-marketplace-config-") {
			t.Fatalf("staging residue %s in %s", entry.Name(), os.TempDir())
		}
	}
}

func commitStagedEdits(stateDir string, extra ...dependencytxn.DesiredFile) DependencyReconciler {
	return func(ctx context.Context, _, _ string, _ bool, edits []StagedConfigEdit) (DependencyLockView, error) {
		desired := make([]dependencytxn.DesiredFile, 0, len(edits)+len(extra))
		for _, edit := range edits {
			file := dependencytxn.DesiredFile{
				Path:     edit.Path,
				Expected: edit.Expected,
				Bytes:    edit.Bytes,
				Mode:     edit.Mode,
			}
			if edit.Expected.Exists {
				file.ExpectedMode = edit.Mode
			}
			desired = append(desired, file)
		}
		desired = append(desired, extra...)
		_, err := dependencytxn.Commit(ctx, stateDir, desired)
		return DependencyLockView{}, err
	}
}
