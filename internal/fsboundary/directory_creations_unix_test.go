//go:build unix

package fsboundary

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDirectoryCreationsPreservesReplacementBeforeFirstOpen(t *testing.T) {
	root, path := tempRoot(t)
	var created DirectoryCreations
	next, err := created.create(root.file, "new", func(parent *os.File, name string) (*os.File, error) {
		original := filepath.Join(path, name)
		if err := os.Rename(original, filepath.Join(path, "retained")); err != nil {
			return nil, err
		}
		if err := os.Mkdir(original, 0o700); err != nil {
			return nil, err
		}
		return openComponent(parent, name)
	})
	mustNoErr(t, "open replacement", err)
	mustNoErr(t, "close replacement", next.Close())

	ordinary, err := root.EnsurePathTracking("ordinary", &created)
	mustNoErr(t, "ensure ordinary directory with tracking", err)
	mustNoErr(t, "close ordinary directory", ordinary.Close())

	mustNoErr(t, "attempt cleanup", created.RemoveEmpty())
	for _, name := range []string{"new", "retained", "ordinary"} {
		info, err := os.Lstat(filepath.Join(path, name))
		if err != nil || !info.IsDir() {
			t.Errorf("cleanup did not preserve %q: %v, %v", name, info, err)
		}
	}
}
