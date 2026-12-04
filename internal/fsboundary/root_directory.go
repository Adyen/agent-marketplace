package fsboundary

import (
	"fmt"
	"os"
	"path/filepath"
)

// RootDirectory returns a Dir for the directory an os.Root has admitted. The
// Dir reads through the root's own descriptor, not through its path, so its
// identities compare with handle identities taken anywhere below it. The
// caller closes the returned Dir.
func RootDirectory(root *os.Root) (*Dir, error) {
	file, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	id, err := identityOf(file)
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("inspect root: %w", err)
	}
	if !id.Mode.IsDir() {
		_ = file.Close()
		return nil, fmt.Errorf("%w: root is not a directory", ErrUnsafePath)
	}
	return &Dir{file: file, path: root.Name(), id: id}, nil
}

// LstatPath returns the no-follow identity of rel below the directory. Each
// parent component is opened from the captured descriptor, and the leaf is
// read through a handle, so the result is handle-derived on every platform.
func (d *Dir) LstatPath(rel string) (Identity, error) {
	dir, leaf := filepath.Dir(filepath.FromSlash(rel)), filepath.Base(filepath.FromSlash(rel))
	if dir == "." {
		return d.LeafIdentity(leaf)
	}
	parent, err := d.OpenPath(dir)
	if err != nil {
		return Identity{}, err
	}
	defer func() { _ = parent.Close() }()
	return parent.LeafIdentity(leaf)
}
