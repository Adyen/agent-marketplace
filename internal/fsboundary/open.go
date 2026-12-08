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
// special file, following links as os.Open does. It is for callers that
// validate the opened object (regular file, size bound) and then read it:
// they must call RestoreBlocking before reading. It does not refuse links;
// use a captured Dir where a link must be refused.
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

// StatIdentity returns the identity of the object at path, following links as
// os.Stat does. Unlike FileInfoIdentity it carries a real device and file ID on
// Windows, because it is read from an opened handle.
func StatIdentity(path string) (Identity, error) { return pathIdentity(path, true) }

// LstatIdentity is StatIdentity without following a link at the final
// component, as os.Lstat does.
func LstatIdentity(path string) (Identity, error) { return pathIdentity(path, false) }

// PathOwnedByCurrentUser reports whether the object at path, not following a
// final link, is owned by the current user. On Windows, objects created by an
// elevated process are owned by the account's default owner (often
// Administrators), so that owner counts too.
func PathOwnedByCurrentUser(path string) (bool, error) { return pathOwnedByCurrentUser(path) }

// SyncDirectory flushes the directory at path to stable storage where the
// platform can. Windows cannot flush a directory handle (NTFS journals
// metadata), so there it only checks that path is a directory.
func SyncDirectory(path string) error { return syncDirectoryPath(path) }

// ErrLockBusy reports that another handle holds a conflicting advisory lock.
var ErrLockBusy = errors.New("fsboundary: lock is held by another handle")

// TryLock takes an advisory lock on file without blocking: exclusive when
// exclusive is true, otherwise shared. It returns an error satisfying ErrLockBusy
// when another handle holds a conflicting lock. The lock is released by Unlock or
// when the file is closed or its process exits, with no stale-lock recovery
// needed. It is flock on Unix and LockFileEx on Windows.
func TryLock(file *os.File, exclusive bool) error { return tryLock(file, exclusive) }

// Unlock releases a lock taken with TryLock.
func Unlock(file *os.File) error { return unlock(file) }

// PathOwnedByTrustedPrincipal reports whether the object at path, not following
// a final link, is owned by the current user or by a principal that administers
// the machine: root on Unix; SYSTEM, Administrators, or TrustedInstaller on
// Windows. It is for files an administrator legitimately provides, such as the
// system Git configuration.
func PathOwnedByTrustedPrincipal(path string) (bool, error) {
	return pathOwnedByTrustedPrincipal(path)
}

// VolumeRoot returns the root directory of the volume holding the absolute path:
// "/" on Unix, and the drive or UNC share root (for example C:\) on Windows. It is
// where a walk down an absolute path starts.
func VolumeRoot(absolute string) string { return volumeRoot(absolute) }

// PathComponents splits an absolute path into the components below its volume
// root. It is the complement of VolumeRoot: VolumeRoot(p) joined with the result
// is p.
func PathComponents(absolute string) []string { return pathComponents(absolute) }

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
