//go:build unix

package fsboundary

import "os"

type directoryCreations struct{}

func (*directoryCreations) create(parent *os.File, name string, openCreated func(*os.File, string) (*os.File, error)) (*os.File, error) {
	if err := mkdirAt(parent, name, 0o755); err != nil {
		return nil, err
	}
	// The first open can return a replacement. It may be used for traversal,
	// but it never proves ownership for rollback.
	return openCreated(parent, name)
}

func (*directoryCreations) finish(bool) error { return nil }
