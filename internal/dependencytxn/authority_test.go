package dependencytxn

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
)

// assertNoStagingResidue fails when dir retains staged transaction temps.
func assertNoStagingResidue(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".dependencytxn-") && strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("staged transaction residue in %s: %s", dir, entry.Name())
		}
	}
}
