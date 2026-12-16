//go:build unix || windows

package fsboundary

import (
	"errors"
	"fmt"
	"path/filepath"
)

var ErrNonCanonicalDir = errors.New("directory path is not its canonical spelling")

// OpenResolvedDir captures an existing directory under its descriptor's path
// spelling, including when the supplied path is an alias.
func OpenResolvedDir(path string) (*Dir, error) {
	dir, err := OpenDir(path)
	if err != nil {
		return nil, err
	}
	actual, err := descriptorDirPath(dir.file)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("read descriptor directory path %s: %w", path, err), dir.Close())
	}
	dir.path = actual
	return dir, nil
}

// OpenCanonicalDir captures a directory only when every path component uses
// its literal directory-entry spelling.
func OpenCanonicalDir(path string) (*Dir, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, fmt.Errorf("%w: %s", ErrNonCanonicalDir, path)
	}
	dir, err := OpenDir(path)
	if err != nil {
		return nil, err
	}
	if dir.Path() != path {
		return nil, errors.Join(fmt.Errorf("%w: %s", ErrNonCanonicalDir, path), dir.Close())
	}
	actual, err := descriptorDirPath(dir.file)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("read descriptor directory path %s: %w", path, err), dir.Close())
	}
	if actual != path {
		return nil, errors.Join(fmt.Errorf("%w: %s", ErrNonCanonicalDir, path), dir.Close())
	}
	return dir, nil
}
