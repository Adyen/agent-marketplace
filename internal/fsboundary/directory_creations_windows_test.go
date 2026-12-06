package fsboundary

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestDirectoryCreationsCleansUpWhenReopeningFails(t *testing.T) {
	root, path := tempRoot(t)
	var created DirectoryCreations
	t.Cleanup(func() { _ = created.Close() })
	want := errors.New("opening the created directory failed")
	opened := false
	next, err := created.create(root.file, "new", func(_ *os.File, _ string) (*os.File, error) {
		info, err := os.Lstat(filepath.Join(path, "new"))
		if err != nil || !info.IsDir() {
			t.Fatalf("expected a created directory before failure: %v, %v", info, err)
		}
		opened = true
		return nil, want
	})
	if !opened || next != nil || !errors.Is(err, want) {
		t.Fatalf("expected the injected reopen failure, got %v, %v", next, err)
	}
	if _, err := os.Lstat(filepath.Join(path, "new")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("created directory remains after reopen failure: %v", err)
	}
}

func TestDirectoryCreationsRemoveOnlyOwnedEmptyDirectories(t *testing.T) {
	base := t.TempDir()
	if err := os.Mkdir(filepath.Join(base, "existing"), 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := OpenDir(base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	var created DirectoryCreations
	t.Cleanup(func() { _ = created.Close() })
	for _, name := range []string{"existing/empty", "new/nested", "populated", "replaced-file", "replaced-directory"} {
		dir, err := root.EnsurePathTracking(filepath.FromSlash(name), &created)
		if err != nil {
			t.Fatal(err)
		}
		if err := dir.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"replaced-file", "replaced-directory"} {
		if err := os.Rename(filepath.Join(base, name), filepath.Join(base, "retained-"+name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(base, "replaced-directory"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"populated/keep.md", "replaced-file"} {
		if err := os.WriteFile(filepath.Join(base, filepath.FromSlash(path)), []byte(path), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := created.RemoveEmpty(); !errors.Is(err, ErrGenerationConflict) {
		t.Fatalf("cleanup did not report the replaced directory: %v", err)
	}
	for _, name := range []string{"existing/empty", "new"} {
		if _, err := os.Lstat(filepath.Join(base, filepath.FromSlash(name))); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("created empty directory %q remains: %v", name, err)
		}
	}
	for _, name := range []string{"existing", "replaced-directory", "retained-replaced-file", "retained-replaced-directory"} {
		if info, err := os.Lstat(filepath.Join(base, name)); err != nil || !info.IsDir() {
			t.Errorf("cleanup did not preserve directory %q: %v", name, err)
		}
	}
	for _, path := range []string{"populated/keep.md", "replaced-file"} {
		if got, err := os.ReadFile(filepath.Join(base, filepath.FromSlash(path))); err != nil || string(got) != path {
			t.Errorf("cleanup did not preserve %q: %q, %v", path, got, err)
		}
	}
}
