package backup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// spec: backup-recovery/archive-output-refusal-keeps-foreign-replacement
func TestArchiveOutputRefusalKeepsForeignReplacement(t *testing.T) {
	parent, foreign := t.TempDir(), t.TempDir()
	retained := filepath.Join(t.TempDir(), "retained-output")
	path := filepath.Join(parent, "backup.tar.gz")
	if err := os.WriteFile(filepath.Join(foreign, "backup.tar.gz"), []byte("foreign inert archive"), 0o640); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("inert source refusal")
	err := withArchiveOutput(path, func(file *os.File) error {
		if info, err := file.Stat(); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("new archive was not private throughout creation: %v", err)
		}
		if _, err := file.Write([]byte("inert partial archive")); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(parent, retained); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(foreign, parent); err != nil {
			t.Fatal(err)
		}
		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatalf("source error lost: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(foreign, "backup.tar.gz")); err != nil || string(data) != "foreign inert archive" {
		t.Fatalf("foreign replacement archive removed: %q %v", data, err)
	}
	if entries, err := os.ReadDir(retained); err != nil || len(entries) != 0 {
		t.Fatalf("attempt archive residue in admitted directory: %v %v", entries, err)
	}
}
