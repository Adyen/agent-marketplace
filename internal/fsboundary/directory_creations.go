package fsboundary

// DirectoryCreations retains cleanup authority only when the platform creates
// a directory and returns its handle in one operation. Windows records these
// creations; Unix leaves them alone because mkdirat returns no handle.
// A DirectoryCreations must not be used concurrently.
type DirectoryCreations struct {
	directoryCreations
}

// Close releases any recorded handles without modifying the tree.
func (c *DirectoryCreations) Close() error {
	if c == nil {
		return nil
	}
	return c.finish(false)
}

// RemoveEmpty removes only verified, recorded directories that are still
// empty, deepest first, and releases their handles. It does nothing on Unix.
func (c *DirectoryCreations) RemoveEmpty() error {
	if c == nil {
		return nil
	}
	return c.finish(true)
}
