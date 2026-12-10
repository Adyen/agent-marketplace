package materialize

import (
	"os"
	"testing"
)

func assertCommandPruneLinkSnapshot(t *testing.T, path, text string, observed os.FileInfo) {
	t.Helper()
	got, err := os.Readlink(path)
	info, statErr := os.Lstat(path)
	if err != nil || statErr != nil || got != text || !os.SameFile(info, observed) || info.Mode() != observed.Mode() || !info.ModTime().Equal(observed.ModTime()) {
		t.Fatalf("link generation changed: %s %q %v %v", path, got, err, statErr)
	}
}
