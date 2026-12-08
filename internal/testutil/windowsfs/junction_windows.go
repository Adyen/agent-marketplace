// Package windowsfs provides native filesystem fixtures for Windows tests.
package windowsfs

import (
	"encoding/binary"
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

// MustJunction creates an NTFS directory junction to an absolute target without
// a shell, Developer Mode, or symlink creation privileges.
func MustJunction(t testing.TB, target, link string) {
	t.Helper()
	if err := os.Mkdir(link, 0o700); err != nil {
		t.Fatalf("create junction directory: %v", err)
	}
	name, err := windows.UTF16PtrFromString(link)
	if err != nil {
		t.Fatalf("encode junction path: %v", err)
	}
	const shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	handle, err := windows.CreateFile(name, windows.GENERIC_WRITE, shareAll, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		t.Fatalf("open junction directory: %v", err)
	}
	defer func() { _ = windows.CloseHandle(handle) }()

	// REPARSE_DATA_BUFFER: an 8-byte header, four uint16 offsets and
	// lengths, then the substitute and print names, each NUL-terminated.
	substitute := windows.StringToUTF16(`\??\` + target)
	printName := windows.StringToUTF16(target)
	pathBytes := 2 * (len(substitute) + len(printName))
	buffer := make([]byte, 16+pathBytes)
	binary.LittleEndian.PutUint32(buffer, windows.IO_REPARSE_TAG_MOUNT_POINT)
	put16 := func(offset, value int) { binary.LittleEndian.PutUint16(buffer[offset:], uint16(value)) }
	put16(4, 8+pathBytes) // ReparseDataLength
	put16(10, 2*(len(substitute)-1))
	put16(12, 2*len(substitute))
	put16(14, 2*(len(printName)-1))
	for i, unit := range append(substitute, printName...) {
		put16(16+2*i, int(unit))
	}
	var returned uint32
	if err := windows.DeviceIoControl(handle, windows.FSCTL_SET_REPARSE_POINT,
		&buffer[0], uint32(len(buffer)), nil, 0, &returned, nil); err != nil {
		t.Fatalf("create junction: %v", err)
	}
	got, err := os.ReadDir(link)
	if err != nil {
		t.Fatalf("read fixture junction: %v", err)
	}
	want, err := os.ReadDir(target)
	if err != nil || len(got) != len(want) {
		t.Fatalf("junction %s does not show the target entries: %v", link, err)
	}
}
