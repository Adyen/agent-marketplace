//go:build windows

package fsboundary

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

// The Windows counterpart of os_unix.go. It follows Go's own os.Root on
// Windows (internal/syscall/windows/at_windows.go in the Go source tree):
//
//   - A captured directory is a handle, and every open is NtCreateFile with
//     RootDirectory set to it and a single path component as the name. This is
//     openat: a path renamed or replaced after capture cannot redirect it.
//   - FILE_OPEN_REPARSE_POINT opens a reparse point (symlink, junction, mount
//     point, any tag) as itself; the handle is then inspected and refused. This
//     is O_NOFOLLOW. OBJ_DONT_REPARSE is not used: it is unavailable on some
//     supported Windows releases.
//   - Rename and delete act on handles opened relative to a captured directory,
//     with POSIX semantics so an open handle elsewhere does not block them.
//
// Links are never honored: readLink refuses, so the Unix link policies refuse.

const (
	shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE

	dirAccess           = windows.FILE_LIST_DIRECTORY | windows.FILE_READ_ATTRIBUTES | windows.FILE_READ_EA | windows.STANDARD_RIGHTS_READ | windows.SYNCHRONIZE
	fileReadAccess      = windows.FILE_READ_DATA | windows.FILE_READ_ATTRIBUTES | windows.FILE_READ_EA | windows.STANDARD_RIGHTS_READ | windows.SYNCHRONIZE
	fileReadWriteAccess = windows.FILE_GENERIC_READ | windows.FILE_GENERIC_WRITE
	deleteAccess        = windows.FILE_READ_ATTRIBUTES | windows.DELETE | windows.SYNCHRONIZE

	// noFollow opens a reparse point as itself instead of resolving it.
	noFollow = windows.FILE_OPEN_REPARSE_POINT

	fileDispositionInformation = 13
	fileDispositionInfoEx      = 64
	fileRenameInformationEx    = 65

	fileRenameReplaceIfExists = 0x1
	fileRenamePOSIXSemantics  = 0x2
	fileRenameIgnoreReadOnly  = 0x40
)

type fileIDInfo struct {
	VolumeSerialNumber uint64
	FileID             [16]byte
}

type fileBasicInfo struct {
	CreationTime   int64
	LastAccessTime int64
	LastWriteTime  int64
	ChangeTime     int64
	FileAttributes uint32
	_              uint32 // Keep 40-byte size on 32-bit Windows.
}

// checkComponentName applies the project's portable filename policy, which
// refuses device names, alternate data streams, a trailing dot or space, and
// characters Windows forbids.
func checkComponentName(name string) error {
	if err := nameutil.ValidateSafeFilename(name); err != nil {
		return fmt.Errorf("%w: %q: %w", ErrUnsafePath, name, err)
	}
	// Windows also treats these superscript digits as DOS device suffixes.
	// Keep the restriction local to filesystem operations on Windows; the
	// shared installed-name validator has historically accepted them.
	base, _, _ := strings.Cut(name, ".")
	// Windows ignores spaces between a DOS device name and its extension.
	switch strings.ToUpper(strings.TrimRight(base, " ")) {
	case "COM¹", "COM²", "COM³", "LPT¹", "LPT²", "LPT³":
		return fmt.Errorf("%w: %q: reserved Windows device name", ErrUnsafePath, name)
	}
	return nil
}

func handleOf(file *os.File) windows.Handle { return windows.Handle(file.Fd()) }

func statusOf(err error) windows.NTStatus {
	status, _ := err.(windows.NTStatus)
	return status
}

// errnoOf maps an NT status to its Win32 error, so errors.Is works with
// fs.ErrNotExist, fs.ErrExist, and fs.ErrPermission. Other errors pass through.
func errnoOf(err error) error {
	if status, ok := err.(windows.NTStatus); ok {
		return status.Errno()
	}
	return err
}

func isNotFound(status windows.NTStatus) bool {
	return status == windows.STATUS_OBJECT_NAME_NOT_FOUND || status == windows.STATUS_OBJECT_PATH_NOT_FOUND || status == windows.STATUS_NO_SUCH_FILE
}

// ntCreate is NtCreateFile relative to parent. Synchronous I/O is always
// requested so the handle works with ordinary blocking reads and writes.
func ntCreate(parent windows.Handle, name *windows.NTUnicodeString, access, disposition, options uint32) (windows.Handle, error) {
	attributes := &windows.OBJECT_ATTRIBUTES{RootDirectory: parent, ObjectName: name, Attributes: windows.OBJ_CASE_INSENSITIVE}
	attributes.Length = uint32(unsafe.Sizeof(*attributes))
	var handle windows.Handle
	var block windows.IO_STATUS_BLOCK
	err := windows.NtCreateFile(&handle, access, attributes, &block, nil, windows.FILE_ATTRIBUTE_NORMAL, shareAll, disposition,
		options|windows.FILE_OPEN_FOR_BACKUP_INTENT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	runtime.KeepAlive(name)
	runtime.KeepAlive(attributes)
	if err != nil {
		return 0, err
	}
	return handle, nil
}

// ntOpen opens the single path component name below the directory handle
// parent. A name with a separator would traverse several components.
func ntOpen(parent windows.Handle, name string, access, disposition, options uint32) (windows.Handle, error) {
	if name == "" || strings.ContainsAny(name, `\/`) {
		return 0, fmt.Errorf("%w: invalid path component %q", ErrUnsafePath, name)
	}
	objectName, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, fmt.Errorf("%w: invalid path component %q: %w", ErrUnsafePath, name, err)
	}
	return ntCreate(parent, objectName, access, disposition, options)
}

// withHandle opens name below parent, runs fn on the handle, and closes it.
func withHandle(parent *os.File, name string, access, disposition, options uint32, fn func(windows.Handle) error) error {
	handle, err := ntOpen(handleOf(parent), name, access, disposition, options)
	if err != nil {
		return errnoOf(err)
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	return fn(handle)
}

func fileInformation(h windows.Handle) (info windows.ByHandleFileInformation, err error) {
	err = windows.GetFileInformationByHandle(h, &info)
	return info, err
}

func isReparsePoint(h windows.Handle) (bool, error) {
	info, err := fileInformation(h)
	return info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0, err
}

func duplicateFile(file *os.File, display string) (*os.File, error) {
	self := windows.CurrentProcess()
	var duplicate windows.Handle
	if err := windows.DuplicateHandle(self, handleOf(file), self, &duplicate, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		return nil, fmt.Errorf("duplicate %s: %w", display, err)
	}
	return os.NewFile(uintptr(duplicate), display), nil
}

// longPath returns an extended-length form of an absolute path, so a root
// below a deep tree opens without the legacy path-length limit.
func longPath(path string) string {
	if strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\\.\`) {
		return path
	}
	path = filepath.Clean(path)
	if strings.HasPrefix(path, `\\`) {
		return `\\?\UNC\` + path[2:]
	}
	return `\\?\` + path
}

// openDirectoryPath opens the already-canonical directory path. Delete sharing
// lets the captured directory be renamed while captured, as on Unix.
func openDirectoryPath(canonical string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(longPath(canonical))
	if err != nil {
		return nil, fmt.Errorf("open root %s: %w", canonical, err)
	}
	handle, err := windows.CreateFile(name, dirAccess, shareAll, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, fmt.Errorf("open root %s: %w", canonical, err)
	}
	info, err := fileInformation(handle)
	if err == nil && info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		err = fmt.Errorf("%w: root is not a directory: %s", ErrUnsafePath, canonical)
	}
	if err != nil {
		return nil, errors.Join(err, windows.CloseHandle(handle))
	}
	return os.NewFile(uintptr(handle), canonical), nil
}

// openFailed classifies a failed relative open into the shared refusal
// identities. what names the kind of entry for messages; only a leaf that is a
// link carries errLeafSymlink, which destination capture uses.
func openFailed(err error, path string, what string) error {
	status := statusOf(err)
	switch {
	case status == windows.STATUS_REPARSE_POINT_ENCOUNTERED && what == "leaf":
		return fmt.Errorf("%w: %s is a link: %w", ErrUnsafePath, path, errLeafSymlink)
	case status == windows.STATUS_REPARSE_POINT_ENCOUNTERED:
		return fmt.Errorf("%w: %s is a link", ErrUnsafePath, path)
	case isNotFound(status):
		return fmt.Errorf("open %s %s: %w", what, path, fs.ErrNotExist)
	case errors.Is(err, ErrUnsafePath):
		return err
	}
	return fmt.Errorf("open %s %s: %w", what, path, errnoOf(err))
}

// openComponent opens one intermediate directory below parent without
// following links. A reparse point of any kind is refused.
func openComponent(parent *os.File, name string) (*os.File, error) {
	path := filepath.Join(parent.Name(), name)
	if name == "." {
		return duplicateFile(parent, path)
	}
	handle, err := ntOpen(handleOf(parent), name, dirAccess, windows.FILE_OPEN, windows.FILE_DIRECTORY_FILE|noFollow)
	if err != nil {
		if statusOf(err) == windows.STATUS_NOT_A_DIRECTORY {
			return nil, fmt.Errorf("%w: %s is not a directory", ErrUnsafePath, path)
		}
		return nil, openFailed(err, path, "path component")
	}
	reparse, err := isReparsePoint(handle)
	if err == nil && reparse {
		err = fmt.Errorf("%w: %s is a link; intermediate path components must be real directories", ErrUnsafePath, path)
	}
	if err != nil {
		return nil, errors.Join(err, windows.CloseHandle(handle))
	}
	return os.NewFile(uintptr(handle), path), nil
}

// openLeaf opens the final component below parent without following links and
// validates that it is a singly linked regular file.
func openLeaf(parent *os.File, name string) (*os.File, Identity, error) {
	path := filepath.Join(parent.Name(), name)
	handle, err := ntOpen(handleOf(parent), name, fileReadAccess, windows.FILE_OPEN, windows.FILE_NON_DIRECTORY_FILE|noFollow)
	if err != nil {
		if statusOf(err) == windows.STATUS_FILE_IS_A_DIRECTORY {
			// A directory, or a directory link, sits at the leaf.
			if isReparsePointAt(parent, name) {
				return nil, Identity{}, fmt.Errorf("%w: %s: %w", ErrUnsafePath, path, errLeafSymlink)
			}
			return nil, Identity{}, fmt.Errorf("%w: leaf is not a regular file: %s", ErrUnsafeFile, path)
		}
		return nil, Identity{}, openFailed(err, path, "leaf")
	}
	info, err := fileInformation(handle)
	if err == nil {
		kind, kindErr := windows.GetFileType(handle)
		switch {
		case info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0:
			err = fmt.Errorf("%w: %s: %w", ErrUnsafePath, path, errLeafSymlink)
		case info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0, kindErr != nil || kind != windows.FILE_TYPE_DISK:
			err = fmt.Errorf("%w: leaf is not a regular file: %s", ErrUnsafeFile, path)
			if kindErr != nil {
				err = fmt.Errorf("%w (%w)", err, kindErr)
			}
		case info.NumberOfLinks != 1:
			err = fmt.Errorf("%w: leaf has %d links: %s", ErrUnsafeFile, info.NumberOfLinks, path)
		}
	}
	if err != nil {
		return nil, Identity{}, errors.Join(err, windows.CloseHandle(handle))
	}
	file := os.NewFile(uintptr(handle), path)
	id, err := identityOf(file)
	if err == nil {
		err = validateLeafIdentity(id, path)
	}
	if err != nil {
		return nil, Identity{}, errors.Join(err, file.Close())
	}
	return file, id, nil
}

// isReparsePointAt reports whether name below parent is a reparse point.
func isReparsePointAt(parent *os.File, name string) (reparse bool) {
	_ = withHandle(parent, name, windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, windows.FILE_OPEN, noFollow, func(h windows.Handle) (err error) {
		reparse, err = isReparsePoint(h)
		return err
	})
	return reparse
}

// identityOf captures identity from the handle, never from a name: volume
// serial number, 128-bit file ID, and link count.
func identityOf(file *os.File) (Identity, error) {
	handle := handleOf(file)
	info, err := fileInformation(handle)
	if err != nil {
		return Identity{}, err
	}
	stat, err := file.Stat()
	if err != nil {
		return Identity{}, err
	}
	id := windowsObjectIdentity(handle, info)
	id.Size = stat.Size()
	id.ModTimeNS = stat.ModTime().UnixNano()
	// ChangeTimeNS stays zero on Windows. NTFS moves the change time when a
	// written handle is closed, so a state read before close and one after it
	// would differ for the same unchanged content.
	id.Links = uint64(info.NumberOfLinks)
	id.Mode = stat.Mode()
	return id, nil
}

func windowsObjectIdentity(handle windows.Handle, info windows.ByHandleFileInformation) Identity {
	id := Identity{
		Device: uint64(info.VolumeSerialNumber),
		Inode:  uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow),
	}
	var extended fileIDInfo
	if windows.GetFileInformationByHandleEx(handle, windows.FileIdInfo, (*byte)(unsafe.Pointer(&extended)), uint32(unsafe.Sizeof(extended))) == nil {
		id.Device = extended.VolumeSerialNumber
		id.Inode = leUint64(extended.FileID[:8])
		id.InodeHigh = leUint64(extended.FileID[8:])
	}
	return id
}

func leUint64(b []byte) (v uint64) {
	for i := 7; i >= 0; i-- {
		v = v<<8 | uint64(b[i])
	}
	return v
}

// FileInfoIdentity derives an identity from file metadata alone. A Windows
// os.FileInfo carries no file ID, volume serial number, change time, or link
// count, so this identity is weaker than one taken from a handle: it compares
// creation time, size, modification time, and mode, reports one link, and
// cannot detect a hard link. It is not comparable with a handle identity.
func FileInfoIdentity(info os.FileInfo) (Identity, error) {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return Identity{}, fmt.Errorf("unexpected stat payload for %s", info.Name())
	}
	return Identity{
		Inode:     uint64(data.CreationTime.HighDateTime)<<32 | uint64(data.CreationTime.LowDateTime),
		Size:      info.Size(),
		ModTimeNS: info.ModTime().UnixNano(),
		Links:     1,
		Mode:      info.Mode(),
	}, nil
}

// ownedByCurrentUser is false: identities carry no owner and no link is
// honored, so no link target is ever accepted.
func ownedByCurrentUser(Identity) bool { return false }

// pathIdentity reads the identity from an opened handle, so it carries the
// volume serial number and file ID that an os.FileInfo does not.
func pathIdentity(path string, follow bool) (Identity, error) {
	name := path
	if filepath.IsAbs(path) {
		name = longPath(path)
	}
	encoded, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return Identity{}, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	flags := uint32(windows.FILE_FLAG_BACKUP_SEMANTICS)
	if !follow {
		flags |= windows.FILE_FLAG_OPEN_REPARSE_POINT
	}
	handle, err := windows.CreateFile(encoded, windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, shareAll, nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil {
		return Identity{}, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	file := os.NewFile(uintptr(handle), path)
	defer func() { _ = file.Close() }()
	return identityOf(file)
}

// ownerSID returns the owner of the object at path.
func ownerSID(path string) (*windows.SID, error) {
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return nil, &fs.PathError{Op: "owner", Path: path, Err: err}
	}
	owner, _, err := descriptor.Owner()
	if err != nil || owner == nil {
		return nil, &fs.PathError{Op: "owner", Path: path, Err: errors.Join(errors.New("no owner"), err)}
	}
	return owner, nil
}

// currentPrincipals returns the SIDs that count as "the current user": the token
// user and the token's default owner, which is Administrators for an elevated
// process.
func currentPrincipals() ([]*windows.SID, error) {
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil {
		return nil, err
	}
	sids := []*windows.SID{user.User.Sid}
	var size uint32
	_ = windows.GetTokenInformation(token, windows.TokenOwner, nil, 0, &size) // reports the required size
	if size == 0 {
		return sids, nil
	}
	buffer := make([]byte, size)
	if err := windows.GetTokenInformation(token, windows.TokenOwner, &buffer[0], size, &size); err != nil {
		return nil, err
	}
	if owner := (*struct{ Owner *windows.SID })(unsafe.Pointer(&buffer[0])).Owner; owner != nil {
		sids = append(sids, owner)
	}
	return sids, nil
}

// pathOwnedByCurrentUser compares the owner SID of the object at path with the
// process token's user and its default owner.
func pathOwnedByCurrentUser(path string) (bool, error) {
	owner, err := ownerSID(path)
	if err != nil {
		return false, err
	}
	return isCurrentPrincipal(owner)
}

// isCurrentPrincipal reports whether sid is the token user or its default owner.
func isCurrentPrincipal(sid *windows.SID) (bool, error) {
	principals, err := currentPrincipals()
	if err != nil {
		return false, err
	}
	for _, principal := range principals {
		if sid.Equals(principal) {
			return true, nil
		}
	}
	return false, nil
}

// administrativeSIDs are the principals that own files an administrator provides.
var administrativeSIDs = []string{
	"S-1-5-18",     // SYSTEM
	"S-1-5-32-544", // BUILTIN\Administrators
	"S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464", // NT SERVICE\TrustedInstaller
}

func pathOwnedByTrustedPrincipal(path string) (bool, error) {
	if owned, err := pathOwnedByCurrentUser(path); err != nil || owned {
		return owned, err
	}
	owner, err := ownerSID(path)
	if err != nil {
		return false, err
	}
	for _, text := range administrativeSIDs {
		sid, err := windows.StringToSid(text)
		if err != nil {
			return false, err
		}
		if owner.Equals(sid) {
			return true, nil
		}
	}
	return false, nil
}

// tryLock takes a non-blocking LockFileEx lock on the first byte. Windows drops
// it when the handle closes or the process exits.
func tryLock(file *os.File, exclusive bool) error {
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if exclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	err := windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, 1, 0, new(windows.Overlapped))
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return errors.Join(ErrLockBusy, err)
	}
	return err
}

func unlock(file *os.File) error {
	return windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, new(windows.Overlapped))
}

// openNoFollow opens path with FILE_FLAG_OPEN_REPARSE_POINT, so a reparse point
// at the final component is opened as itself and then refused as ErrLink. A
// path on disk cannot be a FIFO on Windows, so nonblock changes nothing.
func openNoFollow(path string, flag int, perm os.FileMode, _ bool) (*os.File, error) {
	if flag&os.O_TRUNC != 0 {
		return nil, &fs.PathError{Op: "open", Path: path, Err: errors.New("O_TRUNC is not supported")}
	}
	access := uint32(windows.FILE_READ_DATA | windows.FILE_READ_ATTRIBUTES | windows.FILE_READ_EA | windows.SYNCHRONIZE)
	switch flag & (os.O_RDONLY | os.O_WRONLY | os.O_RDWR) {
	case os.O_WRONLY:
		access = windows.FILE_WRITE_DATA | windows.FILE_WRITE_ATTRIBUTES | windows.FILE_WRITE_EA | windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE
	case os.O_RDWR:
		access |= windows.FILE_WRITE_DATA | windows.FILE_WRITE_ATTRIBUTES | windows.FILE_WRITE_EA
	}
	if flag&os.O_APPEND != 0 {
		access = access&^windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA
	}
	disposition := uint32(windows.OPEN_EXISTING)
	switch {
	case flag&os.O_CREATE != 0 && flag&os.O_EXCL != 0:
		disposition = windows.CREATE_NEW
	case flag&os.O_CREATE != 0:
		disposition = windows.OPEN_ALWAYS
	}
	name := path
	if filepath.IsAbs(path) {
		name = longPath(path)
	}
	encoded, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	attrs := uint32(windows.FILE_ATTRIBUTE_NORMAL)
	if perm&0o200 == 0 {
		attrs = windows.FILE_ATTRIBUTE_READONLY
	}
	attrs |= windows.FILE_FLAG_OPEN_REPARSE_POINT
	if flag&(os.O_WRONLY|os.O_RDWR) == 0 {
		attrs |= windows.FILE_FLAG_BACKUP_SEMANTICS
	}
	handle, err := windows.CreateFile(encoded, access, shareAll, nil, disposition, attrs, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	if reparse, err := isReparsePoint(handle); err != nil || reparse {
		_ = windows.CloseHandle(handle)
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: path, Err: err}
		}
		return nil, fmt.Errorf("%w: %s", ErrLink, path)
	}
	return os.NewFile(uintptr(handle), path), nil
}

// openNonblocking is os.Open: a path on disk cannot be a FIFO on Windows.
func openNonblocking(path string) (*os.File, error) { return os.Open(path) }

func restoreBlocking(*os.File) error { return nil }

// syncDirectoryPath cannot flush on Windows; it checks that path is a directory.
func syncDirectoryPath(path string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve directory %s: %w", path, err)
	}
	dir, err := openDirectoryPath(absolute)
	if err != nil {
		return err
	}
	return dir.Close()
}

// syncDir cannot flush a directory handle on Windows; NTFS journals metadata.
func syncDir(*os.File) error { return nil }

// syncFile flushes a regular file. A read-only handle cannot be flushed, so the
// same object is reopened for write through the handle, never through a path.
// When the file carries FILE_ATTRIBUTE_READONLY, temporarily clear that bit
// around the reopen and flush, then restore that bit on the current mask.
func syncFile(file *os.File) error {
	err := file.Sync()
	if err == nil || !errors.Is(err, fs.ErrPermission) {
		return err
	}
	writable, openErr := ntCreate(handleOf(file), &windows.NTUnicodeString{}, windows.FILE_WRITE_DATA|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		windows.FILE_OPEN, windows.FILE_NON_DIRECTORY_FILE|noFollow)
	if openErr == nil {
		defer func() { _ = windows.CloseHandle(writable) }()
		return windows.FlushFileBuffers(writable)
	}
	if statusOf(openErr) != windows.STATUS_ACCESS_DENIED {
		return fmt.Errorf("reopen %s for sync: %w", file.Name(), errnoOf(openErr))
	}
	attrHandle, attrOpenErr := ntCreate(handleOf(file), &windows.NTUnicodeString{}, windows.FILE_WRITE_ATTRIBUTES|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		windows.FILE_OPEN, windows.FILE_NON_DIRECTORY_FILE|noFollow)
	if attrOpenErr != nil {
		return fmt.Errorf("reopen %s attributes for sync: %w", file.Name(), errnoOf(attrOpenErr))
	}
	defer func() { _ = windows.CloseHandle(attrHandle) }()
	info, attrErr := fileInformation(attrHandle)
	if attrErr != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_READONLY == 0 {
		return fmt.Errorf("reopen %s for sync: %w", file.Name(), errors.Join(errnoOf(openErr), attrErr))
	}
	cleared := info.FileAttributes &^ windows.FILE_ATTRIBUTE_READONLY
	if cleared == 0 {
		cleared = windows.FILE_ATTRIBUTE_NORMAL
	}
	if err := setFileAttributes(attrHandle, cleared); err != nil {
		return fmt.Errorf("clear readonly %s for sync: %w", file.Name(), err)
	}
	var flushErr error
	writable, openErr = ntCreate(handleOf(file), &windows.NTUnicodeString{}, windows.FILE_WRITE_DATA|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		windows.FILE_OPEN, windows.FILE_NON_DIRECTORY_FILE|noFollow)
	if openErr != nil {
		flushErr = fmt.Errorf("reopen %s for sync: %w", file.Name(), errnoOf(openErr))
	} else {
		flushErr = windows.FlushFileBuffers(writable)
		_ = windows.CloseHandle(writable)
	}
	restoreErr := restoreReadOnly(attrHandle)
	if restoreErr != nil {
		restoreErr = fmt.Errorf("restore readonly %s after sync: %w", file.Name(), restoreErr)
	}
	return errors.Join(flushErr, restoreErr)
}

// Windows exposes no atomic set-bit operation for these attributes. Read
// immediately before the write to preserve unrelated changes during the flush.
func restoreReadOnly(handle windows.Handle) error {
	info, err := fileInformation(handle)
	if err != nil {
		return err
	}
	attrs := info.FileAttributes &^ windows.FILE_ATTRIBUTE_NORMAL
	if attrs&windows.FILE_ATTRIBUTE_READONLY != 0 {
		return nil
	}
	return setFileAttributes(handle, attrs|windows.FILE_ATTRIBUTE_READONLY)
}

func setFileAttributes(handle windows.Handle, attrs uint32) error {
	basic := fileBasicInfo{FileAttributes: attrs}
	return windows.SetFileInformationByHandle(handle, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic)))
}

func mkdirAt(parent *os.File, name string, _ os.FileMode) error {
	return withHandle(parent, name, windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, windows.FILE_CREATE, windows.FILE_DIRECTORY_FILE|noFollow,
		func(windows.Handle) error { return nil })
}

func createDirectoryAt(parent *os.File, name string, _ os.FileMode) (*os.File, error) {
	// FILE_CREATE returns a handle to the object we created. Reopening the
	// name for the receipt could instead pin a concurrent replacement.
	h, err := ntOpen(handleOf(parent), name, dirAccess|windows.DELETE, windows.FILE_CREATE, windows.FILE_DIRECTORY_FILE|noFollow)
	if err != nil {
		return nil, errnoOf(err)
	}
	return os.NewFile(uintptr(h), filepath.Join(parent.Name(), name)), nil
}

// discardUnidentifiedDirectory uses the exact handle returned by FILE_CREATE,
// even when no identity could be read from it. Nonempty directories are not removed.
func discardUnidentifiedDirectory(file *os.File) error {
	return deleteHandle(handleOf(file))
}

// rmdirAt removes an empty directory and refuses a link.
func rmdirAt(parent *os.File, name string) error {
	return removeDirectoryAt(parent, name, nil)
}

func removeCreatedDirectoryAt(parent *os.File, name string, expected Identity) error {
	err := removeDirectoryAt(parent, name, &expected)
	if errors.Is(err, windows.ERROR_DIR_NOT_EMPTY) {
		return nil
	}
	return err
}

func removeDirectoryAt(parent *os.File, name string, expected *Identity) (err error) {
	h, err := ntOpen(handleOf(parent), name, deleteAccess, windows.FILE_OPEN, windows.FILE_DIRECTORY_FILE|noFollow)
	if err != nil {
		return errnoOf(err)
	}
	file := os.NewFile(uintptr(h), filepath.Join(parent.Name(), name))
	defer func() { err = errors.Join(err, file.Close()) }()
	reparse, err := isReparsePoint(h)
	if err != nil {
		return err
	}
	if reparse {
		return fmt.Errorf("%w: %s is a link, not a directory", ErrUnsafePath, name)
	}
	if expected != nil {
		actual, err := identityOf(file)
		if err != nil {
			return err
		}
		if !actual.SameObject(*expected) {
			return ErrGenerationConflict
		}
	}
	// The check and delete are on the same handle, not two name lookups.
	return deleteHandle(h)
}

// unlinkAt removes only a non-directory, singly linked leaf. Inspect the
// no-follow handle before checking the type so junctions report ErrUnsafePath.
func unlinkAt(parent *os.File, name string) error {
	return withHandle(parent, name, deleteAccess, windows.FILE_OPEN, noFollow, func(h windows.Handle) error {
		info, err := inspectMutationLeaf(h, name)
		if err != nil {
			return err
		}
		if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
			return windows.STATUS_FILE_IS_A_DIRECTORY.Errno()
		}
		return deleteHandle(h)
	})
}

func inspectMutationLeaf(h windows.Handle, name string) (windows.ByHandleFileInformation, error) {
	info, err := fileInformation(h)
	if err != nil {
		return info, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return info, fmt.Errorf("%w: %s is a reparse point", ErrUnsafePath, name)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 && info.NumberOfLinks != 1 {
		return info, fmt.Errorf("%w: %s has %d links", ErrUnsafeFile, name, info.NumberOfLinks)
	}
	return info, nil
}

// deleteHandle deletes the object behind h with POSIX semantics where the file
// system supports them, so an open handle elsewhere does not block removal,
// and falls back to classic delete otherwise.
func deleteHandle(h windows.Handle) error {
	var block windows.IO_STATUS_BLOCK
	flags := uint32(windows.FILE_DISPOSITION_DELETE | windows.FILE_DISPOSITION_POSIX_SEMANTICS | windows.FILE_DISPOSITION_IGNORE_READONLY_ATTRIBUTE)
	err := windows.NtSetInformationFile(h, &block, (*byte)(unsafe.Pointer(&flags)), uint32(unsafe.Sizeof(flags)), fileDispositionInfoEx)
	if unsupportedClass(err) {
		deleteFile := byte(1)
		err = windows.NtSetInformationFile(h, &block, &deleteFile, 1, fileDispositionInformation)
	}
	return errnoOf(err)
}

// unsupportedClass reports that the OS or file system lacks an information
// class or one of its flags.
func unsupportedClass(err error) bool {
	switch statusOf(err) {
	case windows.STATUS_INVALID_INFO_CLASS, windows.STATUS_INVALID_PARAMETER, windows.STATUS_NOT_SUPPORTED:
		return true
	}
	return false
}

// renameHeader is the fixed part of FILE_RENAME_INFORMATION_EX; the new name
// follows it in the same buffer.
type renameHeader struct {
	Flags         uint32
	RootDirectory windows.Handle
	FileNameLen   uint32
}

// publishStagedAt cannot replace a late arrival when the destination was
// captured as absent. The rename itself enforces that no-replace condition.
func publishStagedAt(srcParent *os.File, src string, dstParent *os.File, dst string, existed bool, stagedID Identity) error {
	return renameAtMode(srcParent, src, dstParent, dst, existed, &stagedID)
}

// renameWithin renames src to dst within parent, replacing dst only when replace.
func renameWithin(parent *os.File, src, dst string, replace bool) error {
	return renameAtMode(parent, src, parent, dst, replace, nil)
}

func renameAtMode(srcParent *os.File, src string, dstParent *os.File, dst string, replace bool, stagedID *Identity) error {
	name, err := windows.UTF16FromString(dst)
	if err != nil {
		return fmt.Errorf("%w: invalid path component %q: %w", ErrUnsafePath, dst, err)
	}
	name = name[:len(name)-1]
	headerSize := unsafe.Offsetof(renameHeader{}.FileNameLen) + unsafe.Sizeof(uint32(0))
	// The request must be at least sizeof(FILE_RENAME_INFORMATION): the fixed
	// part plus one WCHAR, padded to pointer alignment. A shorter length is
	// rejected (STATUS_INFO_LENGTH_MISMATCH) for one-character destinations.
	minimum := (int(headerSize) + 2 + int(unsafe.Alignof(uintptr(0))) - 1) &^ (int(unsafe.Alignof(uintptr(0))) - 1)
	size := max(int(headerSize)+2*len(name), minimum)
	// A uint64-backed buffer keeps the handle field aligned.
	backing := make([]uint64, (size+7)/8)
	header := (*renameHeader)(unsafe.Pointer(&backing[0]))
	header.RootDirectory = handleOf(dstParent)
	header.FileNameLen = uint32(2 * len(name))
	copy(unsafe.Slice((*uint16)(unsafe.Add(unsafe.Pointer(&backing[0]), headerSize)), len(name)), name)
	buffer := (*byte)(unsafe.Pointer(&backing[0]))

	return withHandle(srcParent, src, deleteAccess, windows.FILE_OPEN, noFollow, func(h windows.Handle) error {
		info, err := inspectMutationLeaf(h, src)
		if err != nil {
			return err
		}
		if stagedID != nil && !windowsObjectIdentity(h, info).SameObject(*stagedID) {
			return fmt.Errorf("%w: staged file %s was replaced before publication", ErrGenerationConflict, src)
		}
		if replace {
			// Refuse an unsafe leaf observed at the destination. The rename is still
			// name-based; this does not pin the destination's identity.
			err := withHandle(dstParent, dst, windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, windows.FILE_OPEN, noFollow,
				func(target windows.Handle) error {
					_, err := inspectMutationLeaf(target, dst)
					return err
				})
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		var block windows.IO_STATUS_BLOCK
		header.Flags = fileRenamePOSIXSemantics
		if replace {
			header.Flags |= fileRenameReplaceIfExists | fileRenameIgnoreReadOnly
		}
		err = windows.NtSetInformationFile(h, &block, buffer, uint32(size), fileRenameInformationEx)
		if unsupportedClass(err) {
			// Without the extended rename, retry with the classic class, which
			// has no POSIX semantics. Its flag is just "replace if it exists".
			header.Flags = 0
			if replace {
				header.Flags = 1
			}
			err = windows.NtSetInformationFile(h, &block, buffer, uint32(size), windows.FileRenameInformation)
		}
		return errnoOf(err)
	})
}

// createExclusiveAt creates a brand-new regular file open for reading and
// writing. An existing name reports fs.ErrExist; a link is never followed.
func createExclusiveAt(parent *os.File, name string) (*os.File, error) {
	handle, err := ntOpen(handleOf(parent), name, fileReadWriteAccess, windows.FILE_CREATE, windows.FILE_NON_DIRECTORY_FILE|noFollow)
	if err != nil {
		return nil, errnoOf(err)
	}
	return os.NewFile(uintptr(handle), name), nil
}

// openPersistentAt opens name for reading and writing, creating it when
// absent. The leaf must be a singly linked regular file and is never a followed
// link. The mode is a Unix concept and is not applied.
func openPersistentAt(parent *os.File, name string, _ fs.FileMode, display string) (*os.File, error) {
	handle, err := ntOpen(handleOf(parent), name, fileReadWriteAccess, windows.FILE_OPEN_IF, windows.FILE_NON_DIRECTORY_FILE|noFollow)
	if err != nil {
		if statusOf(err) == windows.STATUS_FILE_IS_A_DIRECTORY {
			if isReparsePointAt(parent, name) {
				return nil, fmt.Errorf("%w: %s is a reparse point", ErrUnsafePath, name)
			}
			return nil, ErrUnsafeFile
		}
		return nil, errnoOf(err)
	}
	info, err := fileInformation(handle)
	if err == nil {
		switch {
		case info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0:
			err = fmt.Errorf("%w: %s is a link", ErrUnsafePath, name)
		case info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0, info.NumberOfLinks != 1:
			err = ErrUnsafeFile
		}
	}
	if err != nil {
		return nil, errors.Join(err, windows.CloseHandle(handle))
	}
	return os.NewFile(uintptr(handle), display), nil
}

// isSymlinkAt is false: links are never honored on Windows, so a refused
// intermediate component keeps its original refusal.
func isSymlinkAt(*os.File, string) bool { return false }

// readLink refuses: symlinks, junctions, and mount points are not honored.
func readLink(_ *os.File, name string) (string, error) {
	return "", fmt.Errorf("%w: links are not honored on Windows: %s", ErrUnsafePath, name)
}

// openFilesystemRoot is unreachable because no link is ever honored.
func openFilesystemRoot() (*os.File, error) {
	return nil, fmt.Errorf("%w: links outside the captured root are not honored on Windows", ErrUnsafePath)
}

// volumeRoot returns the drive or UNC share root of path, with its separator.
func volumeRoot(path string) string {
	return filepath.VolumeName(path) + string(filepath.Separator)
}

// pathComponents splits absolute below its volume root.
func pathComponents(absolute string) []string {
	rest := strings.TrimPrefix(filepath.Clean(absolute), filepath.VolumeName(absolute))
	rest = strings.TrimPrefix(rest, string(filepath.Separator))
	if rest == "" || rest == "." {
		return nil
	}
	return strings.Split(rest, string(filepath.Separator))
}

// leafIdentity reads the identity of name below the captured directory from a
// handle opened on the entry itself, without following a link.
func (d *Dir) leafIdentity(name string) (Identity, error) {
	handle, err := ntOpen(handleOf(d.file), name, windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, windows.FILE_OPEN, noFollow|windows.FILE_OPEN_FOR_BACKUP_INTENT)
	if err != nil {
		return Identity{}, errnoOf(err)
	}
	file := os.NewFile(uintptr(handle), filepath.Join(d.path, name))
	defer func() { _ = file.Close() }()
	return identityOf(file)
}

// ownedPrivately compares the directory's owner, read from its open handle,
// with the current principals. Identities carry no owner on Windows, so the
// answer comes from the security descriptor of the captured object.
func (d *Dir) ownedPrivately() (bool, error) {
	descriptor, err := windows.GetSecurityInfo(handleOf(d.file), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false, &fs.PathError{Op: "owner", Path: d.path, Err: err}
	}
	owner, _, err := descriptor.Owner()
	if err != nil || owner == nil {
		return false, &fs.PathError{Op: "owner", Path: d.path, Err: errors.Join(errors.New("no owner"), err)}
	}
	return isCurrentPrincipal(owner)
}
