package fsboundary

import (
	"errors"
	"os"
)

// ErrLink reports that the final component of a path is a link (a symlink on
// Unix; a symlink, junction, or other reparse point on Windows) where the caller
// asked not to follow one.
var ErrLink = errors.New("fsboundary: path is a link")

// OpenNonblocking opens path read-only without blocking on a FIFO or another
// special file, following links as os.Open does.
func OpenNonblocking(path string) (*os.File, error) { return openNonblocking(path) }

// RestoreBlocking returns a file opened with OpenNonblocking to blocking mode.
func RestoreBlocking(file *os.File) error { return restoreBlocking(file) }

// OpenNoFollow opens path like os.OpenFile but never follows a link at the final
// component: it fails with an error satisfying ErrLink instead. Ancestors are
// resolved normally, so use a captured Dir where those must be pinned too.
// flag may combine O_RDONLY, O_WRONLY, O_RDWR, O_CREATE, O_EXCL, and O_APPEND.
// Exclusive creation can report fs.ErrExist for any existing entry, including
// a link, without inspecting it. Windows rejects O_TRUNC; Unix passes it
// through to the native open.
func OpenNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	return openNoFollow(path, flag, perm, false)
}

// OpenNoFollowNonblocking is OpenNoFollow for callers that must not block on a
// FIFO or another special file: the caller validates the opened object and
// calls RestoreBlocking before reading.
func OpenNoFollowNonblocking(path string, flag int, perm os.FileMode) (*os.File, error) {
	return openNoFollow(path, flag, perm, true)
}

// LeafIdentity returns the identity of the entry named name directly below the
// captured directory, without following a link at name (the Lstat contract). On
// Windows it is read from a handle opened on the entry itself, so it is
// comparable with identities from FileIdentity and Dir.Identity; a FileInfo is
// not, because it carries no file ID.
func (d *Dir) LeafIdentity(name string) (Identity, error) {
	if err := validLeafName(name); err != nil {
		return Identity{}, err
	}
	return d.leafIdentity(name)
}

// LeafMetadata returns metadata and identity for the same direct directory
// entry, without following a link at name.
func (d *Dir) LeafMetadata(name string) (os.FileInfo, Identity, error) {
	if err := validLeafName(name); err != nil {
		return nil, Identity{}, err
	}
	return d.leafMetadata(name)
}

func StatIdentity(path string) (Identity, error) { return pathIdentity(path, true) }

func LstatIdentity(path string) (Identity, error) { return pathIdentity(path, false) }

func SyncDirectory(path string) error { return syncDirectoryPath(path) }
