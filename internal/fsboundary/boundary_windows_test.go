//go:build windows

package fsboundary

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/Adyen/agent-marketplace/internal/testutil/windowsfs"
)

// Each protection below is tested with a control proving the hazard is real
// (a following implementation would have succeeded), so a refusal cannot pass
// vacuously.

func openFileErr(root *Dir, rel string) error {
	file, _, err := root.OpenFile(rel)
	if file != nil {
		_ = file.Close()
	}
	return err
}

func openPathErr(root *Dir, rel string) error {
	dir, err := root.OpenPath(rel)
	if dir != nil {
		_ = dir.Close()
	}
	return err
}

func ensurePathErr(root *Dir, rel string) error {
	dir, err := root.EnsurePath(rel)
	if dir != nil {
		_ = dir.Close()
	}
	return err
}

func persistentErr(root *Dir, name string) error {
	file, err := root.OpenPersistentFile(name, 0o600)
	if file != nil {
		_ = file.Close()
	}
	return err
}

func captureErr(root *Dir, rel string, policy LinkPolicy) error {
	dest, err := CaptureDestination(root, rel, policy)
	if dest != nil {
		_ = dest.Close()
	}
	return err
}

// mustUnhandledReparsePoint turns the empty file or directory at path into a
// reparse point whose tag no driver claims. It is not a name-surrogate link and
// needs no privilege; opening it without FILE_OPEN_REPARSE_POINT fails, so an
// implementation that does not open reparse points as themselves cannot pass
// by accident. It stands for every reparse point other than a symlink or
// junction (cloud placeholders, deduplicated files, and similar).
func mustUnhandledReparsePoint(t *testing.T, path string, directory bool) {
	t.Helper()
	if directory {
		mustMkdir(t, path)
	} else {
		mustWrite(t, path, nil, 0o600)
	}
	name, err := windows.UTF16PtrFromString(path)
	mustNoErr(t, "encode path", err)
	handle, err := windows.CreateFile(name, windows.GENERIC_WRITE, shareAll, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	mustNoErr(t, "open to set a reparse point", err)
	defer func() { _ = windows.CloseHandle(handle) }()

	// REPARSE_DATA_BUFFER: tag, data length, reserved, payload. The tag is in
	// the Microsoft range but unassigned; it is used only on temporary files.
	buffer := struct {
		Tag        uint32
		DataLength uint16
		Reserved   uint16
		Payload    [4]byte
	}{Tag: 0x8000F0F0, DataLength: 4, Payload: [4]byte{'t', 'e', 's', 't'}}
	var returned uint32
	const fsctlSetReparsePoint = 0x000900A4
	if err := windows.DeviceIoControl(handle, fsctlSetReparsePoint, (*byte)(unsafe.Pointer(&buffer)), uint32(unsafe.Sizeof(buffer)), nil, 0, &returned, nil); err != nil {
		t.Skipf("host cannot set a test reparse point: %v", err)
	}
	if _, err := os.ReadFile(path); err == nil && !directory {
		t.Fatalf("%s is not a reparse point: an ordinary read succeeded", path)
	}
}

// settle waits for the file system clock to advance so a rewrite is visible
// through modification and change times. Like the Unix contract, the boundary
// is not a compare-and-swap against a writer finishing inside one clock tick.
func settle() { time.Sleep(40 * time.Millisecond) }

// spec: platform-support/directory-junction-below-a-harness-root-is-refused
func TestWindowsRefusesLinks(t *testing.T) {
	root, path := tempRoot(t)
	mustMkdir(t, filepath.Join(path, "real"))
	mustWrite(t, filepath.Join(path, "real", "file.txt"), []byte("outside via link"), 0o600)
	windowsfs.MustJunction(t, filepath.Join(path, "real"), filepath.Join(path, "junction"))
	beforeJunction, err := root.LeafIdentity("junction")
	mustNoErr(t, "inspect the original junction", err)

	wantErr(t, "OpenPersistentFile of a real directory", persistentErr(root, "real"), ErrUnsafeFile)
	// Controls: the real path opens, and the junction really reaches the bytes.
	mustNoErr(t, "control open", openFileErr(root, `real\file.txt`))
	if data, err := os.ReadFile(filepath.Join(path, "junction", "file.txt")); err != nil || string(data) != "outside via link" {
		t.Fatalf("junction control: %q %v", data, err)
	}

	for _, c := range []struct {
		what string
		err  error
	}{
		{"OpenFile through a junction", openFileErr(root, `junction\file.txt`)},
		{"OpenFile of a junction leaf", openFileErr(root, "junction")},
		{"OpenPersistentFile of a junction leaf", persistentErr(root, "junction")},
		{"Unlink of a junction", root.Unlink("junction")},
		{"OpenPath of a junction", openPathErr(root, "junction")},
		{"EnsurePath through a junction", ensurePathErr(root, `junction\created`)},
		{"capture through a junction", captureErr(root, `junction\file.txt`, LinkPolicyRepository)},
		{"capture of a junction (user policy)", captureErr(root, "junction", LinkPolicyUser)},
		{"Rmdir of a junction", root.Rmdir("junction")},
	} {
		wantErr(t, c.what, c.err, ErrUnsafePath)
	}
	afterJunction, err := root.LeafIdentity("junction")
	mustNoErr(t, "inspect the preserved junction", err)
	if !afterJunction.SameState(beforeJunction) {
		t.Fatal("the junction changed during refused operations")
	}
	for _, name := range []string{"real", "junction"} {
		if got := mustRead(t, filepath.Join(path, name, "file.txt")); got != "outside via link" {
			t.Errorf("%s target bytes changed: %q", name, got)
		}
	}
	mustContainOnly := func(dir string, names ...string) {
		t.Helper()
		entries, err := os.ReadDir(dir)
		mustNoErr(t, "list "+dir, err)
		if len(entries) != len(names) {
			t.Fatalf("%s: unexpected entries: %v; want %v", dir, entries, names)
		}
		for i, entry := range entries {
			if entry.Name() != names[i] {
				t.Errorf("%s: entry %q, want %q", dir, entry.Name(), names[i])
			}
		}
	}
	mustContainOnly(path, "junction", "real")
	mustContainOnly(filepath.Join(path, "real"), "file.txt")
}

// Reparse points that are not symlinks or junctions (cloud placeholders,
// deduplicated files, and similar) are refused too. This is separate from the
// junction test so an unavailable synthetic fixture cannot hide those checks.
func TestWindowsRefusesOtherReparsePoints(t *testing.T) {
	root, path := tempRoot(t)
	mustUnhandledReparsePoint(t, filepath.Join(path, "stub.txt"), false)
	mustUnhandledReparsePoint(t, filepath.Join(path, "stubdir"), true)
	for _, c := range []struct {
		what string
		err  error
	}{
		{"OpenFile of a reparse-point file", openFileErr(root, "stub.txt")},
		{"OpenPersistentFile of a reparse-point file", persistentErr(root, "stub.txt")},
		{"OpenPath of a reparse-point directory", openPathErr(root, "stubdir")},
		{"capture of a reparse-point file", captureErr(root, "stub.txt", LinkPolicyRepository)},
		{"Rmdir of a reparse-point directory", root.Rmdir("stubdir")},
	} {
		wantErr(t, c.what, c.err, ErrUnsafePath)
	}
	if _, err := os.Lstat(filepath.Join(path, "stubdir")); err != nil {
		t.Errorf("Rmdir removed the reparse-point directory: %v", err)
	}
}

// Paths with characters a shell would interpret must work: no step may pass them
// through cmd.exe.
func TestWindowsJunctionsUnderShellSpecialPaths(t *testing.T) {
	base := filepath.Join(t.TempDir(), "a&b (c) ^d")
	mustMkdir(t, filepath.Join(base, "real"))
	windowsfs.MustJunction(t, filepath.Join(base, "real"), filepath.Join(base, "junction"))
	root, err := OpenDir(base)
	mustNoErr(t, "OpenDir", err)
	defer func() { _ = root.Close() }()
	wantErr(t, "OpenPath of a junction below a shell-special path", openPathErr(root, "junction"), ErrUnsafePath)
	mustNoErr(t, "control: the real directory", openPathErr(root, "real"))
}

// File symlinks need Developer Mode or administrator rights to create; this runs
// where the host allows it (including CI). TestWindowsRefusesLinks covers the
// same open path without privilege.
func TestWindowsRefusesFileSymlinkLeaf(t *testing.T) {
	root, path := tempRoot(t)
	mustWrite(t, filepath.Join(path, "target.txt"), []byte("outside via link"), 0o600)
	mustSymlink(t, filepath.Join(path, "target.txt"), filepath.Join(path, "link.txt"))
	if data, err := os.ReadFile(filepath.Join(path, "link.txt")); err != nil || string(data) != "outside via link" {
		t.Fatalf("symlink control: %q %v", data, err)
	}
	wantErr(t, "OpenFile of a symlink", openFileErr(root, "link.txt"), ErrUnsafePath)
	wantErr(t, "capture of a symlink (user policy)", captureErr(root, "link.txt", LinkPolicyUser), ErrUnsafePath)
	wantErr(t, "unlink of a file symlink", root.Unlink("link.txt"), ErrUnsafePath)
	if target, err := os.Readlink(filepath.Join(path, "link.txt")); err != nil || target != filepath.Join(path, "target.txt") {
		t.Fatalf("unlink changed the symlink: %q, %v", target, err)
	}
	if got := mustRead(t, filepath.Join(path, "target.txt")); got != "outside via link" {
		t.Fatalf("the symlink target changed: %q", got)
	}
}

// spec: platform-support/hard-linked-output-is-refused
func TestWindowsRefusesHardLinkedLeaf(t *testing.T) {
	root, path := tempRoot(t)
	mustWrite(t, filepath.Join(path, "single.txt"), []byte("one name"), 0o600)
	mustWrite(t, filepath.Join(path, "linked.txt"), []byte("two names"), 0o600)
	mustNoErr(t, "create hard link", os.Link(filepath.Join(path, "linked.txt"), filepath.Join(path, "alias.txt")))

	file, id, err := root.OpenFile("single.txt")
	mustNoErr(t, "control open of a singly linked file", err)
	_ = file.Close()
	if id.Links != 1 {
		t.Fatalf("control link count = %d, want 1", id.Links)
	}
	for _, name := range []string{"linked.txt", "alias.txt"} {
		wantErr(t, "OpenFile("+name+")", openFileErr(root, name), ErrUnsafeFile)
	}
	wantErr(t, "OpenPersistentFile of a hard-linked file", persistentErr(root, "linked.txt"), ErrUnsafeFile)
	if got := mustRead(t, filepath.Join(path, "alias.txt")); got != "two names" {
		t.Fatalf("hard-linked bytes changed: %q", got)
	}
}

// spec: platform-support/windows-special-names-are-refused
func TestWindowsRefusesSpecialNames(t *testing.T) {
	root, path := tempRoot(t)
	mustWrite(t, filepath.Join(path, "ordinary.txt"), []byte("ok"), 0o600)
	mustNoErr(t, "control: ordinary name", openFileErr(root, "ordinary.txt"))
	mustWrite(t, filepath.Join(path, "report .txt"), []byte("spaces before extension"), 0o600)
	mustNoErr(t, "control: ordinary name with a space before its extension", openFileErr(root, "report .txt"))
	for _, name := range []string{"nul", "NUL.txt", "con", "aux.md", "com1", "lpt9.log", "COM¹.txt", "COM¹ .txt", "com²", "LPT³.log", "LPT³   .log", "report:stream", "trailing.", "trailing ", `a"b`, "a*b", "a?b"} {
		wantErr(t, "OpenFile("+name+")", openFileErr(root, name), ErrUnsafePath)
		wantErr(t, "Mkdir("+name+")", root.Mkdir(name, 0o755), ErrUnsafePath)
		wantErr(t, "OpenPersistentFile("+name+")", persistentErr(root, name), ErrUnsafePath)
		wantErr(t, "Unlink("+name+")", root.Unlink(name), ErrUnsafePath)
		wantErr(t, "Rename from "+name, root.Rename(name, "moved.txt"), ErrUnsafePath)
		wantErr(t, "Rename to "+name, root.Rename("ordinary.txt", name), ErrUnsafePath)
	}
	if entries, err := os.ReadDir(path); err != nil || len(entries) != 2 || entries[0].Name() != "ordinary.txt" || entries[1].Name() != "report .txt" {
		t.Fatalf("a refused name changed the directory: %v %v", entries, err)
	}
	for name, want := range map[string]string{"ordinary.txt": "ok", "report .txt": "spaces before extension"} {
		if got := mustRead(t, filepath.Join(path, name)); got != want {
			t.Errorf("a refused name changed %s: %q", name, got)
		}
	}
}

func TestWindowsCanonicalDirectorySpelling(t *testing.T) {
	_, parent := tempRoot(t)
	path := filepath.Join(parent, "MixedCase")
	mustMkdir(t, path)
	dir, err := OpenCanonicalDir(path)
	mustNoErr(t, "capture canonical spelling", err)
	mustNoErr(t, "close directory", dir.Close())
	if alias, err := OpenCanonicalDir(filepath.Join(parent, "mixedcase")); !errors.Is(err, ErrNonCanonicalDir) {
		if alias != nil {
			_ = alias.Close()
		}
		t.Fatalf("case alias: got %v, want ErrNonCanonicalDir", err)
	}
}

// A captured directory stays the operation's target after its path is renamed
// and a decoy takes the old path. This needs the captured handle to share delete
// access, and is what makes the boundary handle-bound.
func TestWindowsOperationsStayBoundToTheCapturedDirectory(t *testing.T) {
	parent := t.TempDir()
	original, moved := filepath.Join(parent, "captured"), filepath.Join(parent, "moved")
	mustMkdir(t, original)
	root, err := OpenDir(original)
	mustNoErr(t, "OpenDir", err)
	defer func() { _ = root.Close() }()
	mustNoErr(t, "rename the captured directory (its handle must allow it)", os.Rename(original, moved))
	mustMkdir(t, original) // decoy replacement tree

	file, name, err := root.CreateTemp("staged-*")
	mustNoErr(t, "CreateTemp", err)
	_ = file.Close()
	mustNoErr(t, "Mkdir", root.Mkdir("child", 0o755))
	persistent, err := root.OpenPersistentFile("state.json", 0o600)
	mustNoErr(t, "OpenPersistentFile", err)
	_ = persistent.Close()

	for _, entry := range []string{name, "child", "state.json"} {
		if _, err := os.Stat(filepath.Join(moved, entry)); err != nil {
			t.Errorf("%s is not in the captured (moved) directory: %v", entry, err)
		}
	}
	if decoy, err := os.ReadDir(original); err != nil || len(decoy) != 0 {
		t.Fatalf("operations leaked into the replacement tree: %v %v", decoy, err)
	}
	mustNoErr(t, "Sync of a captured directory", root.Sync())
}

func TestWindowsMkdirUnlinkRmdirNeverFollowLinks(t *testing.T) {
	root, path := tempRoot(t)
	mustMkdir(t, filepath.Join(path, "real"))
	mustWrite(t, filepath.Join(path, "real", "keep.txt"), []byte("keep"), 0o600)
	windowsfs.MustJunction(t, filepath.Join(path, "real"), filepath.Join(path, "junction"))
	mustWrite(t, filepath.Join(path, "plain.txt"), []byte("remove me"), 0o600)
	mustMkdir(t, filepath.Join(path, "empty"))
	mustWrite(t, filepath.Join(path, "real", "sub.txt"), []byte("x"), 0o600)

	// Controls: ordinary Mkdir, Unlink and Rmdir work and report the usual errors.
	mustNoErr(t, "Mkdir", root.Mkdir("fresh", 0o755))
	wantErr(t, "Mkdir of an existing directory", root.Mkdir("fresh", 0o755), fs.ErrExist)
	mustNoErr(t, "Unlink", root.Unlink("plain.txt"))
	wantErr(t, "Unlink of a missing name", root.Unlink("plain.txt"), fs.ErrNotExist)
	mustNoErr(t, "Rmdir of an empty directory", root.Rmdir("empty"))
	if err := root.Rmdir("real"); err == nil {
		t.Fatal("Rmdir removed a non-empty directory")
	}

	wantErr(t, "Mkdir over a junction", root.Mkdir("junction", 0o755), fs.ErrExist)
	wantErr(t, "Unlink of a junction", root.Unlink("junction"), ErrUnsafePath)
	if _, err := os.Lstat(filepath.Join(path, "junction")); err != nil {
		t.Errorf("the junction was removed: %v", err)
	}
	if got := mustRead(t, filepath.Join(path, "real", "keep.txt")); got != "keep" {
		t.Errorf("the junction target lost content: %q", got)
	}
}

// stage creates a staged file below staging and returns its name.
func stage(t *testing.T, staging *Dir, content string) string {
	t.Helper()
	file, name, err := staging.CreateTemp("publish-*")
	mustNoErr(t, "CreateTemp", err)
	_, err = file.WriteString(content)
	mustNoErr(t, "write staged file", err)
	mustNoErr(t, "close staged file", file.Close())
	return name
}

// stagingDir captures a staging directory below the root.
func stagingDir(t *testing.T, root *Dir, rootPath string) *Dir {
	t.Helper()
	mustMkdir(t, filepath.Join(rootPath, "staging"))
	staging, err := root.OpenPath("staging")
	mustNoErr(t, "OpenPath(staging)", err)
	t.Cleanup(func() { _ = staging.Close() })
	return staging
}

func capture(t *testing.T, root *Dir, rel string) *Destination {
	t.Helper()
	dest, err := CaptureDestination(root, rel, LinkPolicyRepository)
	mustNoErr(t, "CaptureDestination("+rel+")", err)
	t.Cleanup(func() { _ = dest.Close() })
	return dest
}

func TestWindowsPublishReplacesAndCreatesDestinations(t *testing.T) {
	root, path := tempRoot(t)
	staging := stagingDir(t, root, path)
	config := filepath.Join(path, "config.yaml")

	dest := capture(t, root, "config.yaml")
	if dest.Exists() {
		t.Fatal("destination should be absent")
	}
	first := stage(t, staging, "first")
	mustNoErr(t, "publish to an absent destination", dest.Publish(staging, first))
	if got := mustRead(t, config); got != "first" {
		t.Fatalf("published bytes = %q", got)
	}
	if _, err := os.Stat(filepath.Join(path, "staging", first)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the staged file survived a successful publish: %v", err)
	}

	// Replace the destination while a boundary handle holds it open. Boundary
	// handles share delete access and rename has POSIX semantics, so this works.
	reader, _, err := root.OpenFile("config.yaml")
	mustNoErr(t, "open the destination", err)
	defer func() { _ = reader.Close() }()
	settle()
	dest = capture(t, root, "config.yaml")
	mustNoErr(t, "publish over a destination held open by a boundary handle", dest.Publish(staging, stage(t, staging, "second")))
	if got := mustRead(t, config); got != "second" {
		t.Fatalf("replaced bytes = %q", got)
	}
}

// Another program that holds the destination without delete sharing (many
// editors and scanners do) makes replacement impossible on Windows. Publication
// must fail closed and succeed once that program lets go.
func TestWindowsPublishFailsClosedWhenAnotherProgramHoldsTheDestination(t *testing.T) {
	root, path := tempRoot(t)
	config := filepath.Join(path, "config.yaml")
	mustWrite(t, config, []byte("original"), 0o600)
	staging := stagingDir(t, root, path)
	name := stage(t, staging, "published")
	dest := capture(t, root, "config.yaml")

	holder, err := os.Open(config) // no FILE_SHARE_DELETE
	mustNoErr(t, "hold the destination", err)
	t.Cleanup(func() { _ = holder.Close() })
	if err := dest.Publish(staging, name); err == nil {
		t.Fatal("publish succeeded although another program holds the destination")
	}
	_ = holder.Close()
	if got := mustRead(t, config); got != "original" {
		t.Fatalf("a failed publish changed the destination: %q", got)
	}
	if _, err := os.Stat(filepath.Join(path, "staging", name)); err != nil {
		t.Fatalf("a failed publish removed the staged file: %v", err)
	}
	mustNoErr(t, "publish after the holder closed", dest.Publish(staging, name))
	if got := mustRead(t, config); got != "published" {
		t.Fatalf("published bytes = %q", got)
	}
}

// spec: platform-support/windows-publication-refuses-a-replaced-staged-file
func TestWindowsPublishRefusesStagedFileReplacement(t *testing.T) {
	root, path := tempRoot(t)
	staging := stagingDir(t, root, path)
	name := stage(t, staging, "flushed contents")
	dest := capture(t, root, "new.txt")
	stagedPath := filepath.Join(path, "staging", name)
	retained := filepath.Join(path, "staging", "retained")
	err := dest.publish(staging, name, func() {
		mustNoErr(t, "move flushed file aside", os.Rename(stagedPath, retained))
		mustWrite(t, stagedPath, []byte("replacement contents"), 0o600)
	})
	wantErr(t, "publish replaced staging", err, ErrGenerationConflict)
	if _, err := os.Lstat(filepath.Join(path, "new.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("destination did not stay absent: %v", err)
	}
	for name, want := range map[string]string{stagedPath: "replacement contents", retained: "flushed contents"} {
		if got := mustRead(t, name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	mustNoErr(t, "publish the untouched flushed file", dest.Publish(staging, "retained"))
	if got := mustRead(t, filepath.Join(path, "new.txt")); got != "flushed contents" {
		t.Fatalf("published bytes = %q", got)
	}
}

// spec: platform-support/windows-rename-and-unlink-refuse-observed-hard-links
func TestWindowsRenameAndUnlinkRefuseHardLinks(t *testing.T) {
	root, path := tempRoot(t)
	mustWrite(t, filepath.Join(path, "linked.txt"), []byte("linked"), 0o600)
	mustNoErr(t, "make a second link", os.Link(filepath.Join(path, "linked.txt"), filepath.Join(path, "alias.txt")))
	mustWrite(t, filepath.Join(path, "plain.txt"), []byte("ordinary"), 0o600)
	wantErr(t, "unlink hard link", root.Unlink("linked.txt"), ErrUnsafeFile)
	wantErr(t, "rename hard-linked source", root.Rename("linked.txt", "moved.txt"), ErrUnsafeFile)
	wantErr(t, "replace hard-linked destination", root.Rename("plain.txt", "linked.txt"), ErrUnsafeFile)
	for _, name := range []string{"linked.txt", "alias.txt"} {
		if got := mustRead(t, filepath.Join(path, name)); got != "linked" {
			t.Fatalf("%s changed: %q", name, got)
		}
	}
	if got := mustRead(t, filepath.Join(path, "plain.txt")); got != "ordinary" {
		t.Fatalf("ordinary source changed: %q", got)
	}
	if _, err := os.Lstat(filepath.Join(path, "moved.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("refused rename left a destination: %v", err)
	}
	mustWrite(t, filepath.Join(path, "regular.txt"), []byte("old"), 0o600)
	mustNoErr(t, "replace a singly linked file", root.Rename("plain.txt", "regular.txt"))
	if got := mustRead(t, filepath.Join(path, "regular.txt")); got != "ordinary" {
		t.Fatalf("ordinary rename did not replace bytes: %q", got)
	}
	mustNoErr(t, "unlink a singly linked file", root.Unlink("regular.txt"))
}

// spec: platform-support/windows-publication-preserves-a-late-arriving-destination
func TestWindowsPublishPreservesLateArrival(t *testing.T) {
	root, path := tempRoot(t)
	staging := stagingDir(t, root, path)
	name := stage(t, staging, "staged contents")
	dest := capture(t, root, "new.txt")
	target := filepath.Join(path, "new.txt")
	err := dest.publish(staging, name, func() {
		mustWrite(t, target, []byte("late arrival"), 0o600)
	})
	wantErr(t, "publish over a late arrival", err, ErrGenerationConflict)
	if got := mustRead(t, target); got != "late arrival" {
		t.Fatalf("destination changed: %q", got)
	}
	if got := mustRead(t, filepath.Join(path, "staging", name)); got != "staged contents" {
		t.Fatalf("staging changed: %q", got)
	}
	mustNoErr(t, "remove the late arrival", os.Remove(target))
	mustNoErr(t, "publish to the absent destination", dest.Publish(staging, name))
	if got := mustRead(t, target); got != "staged contents" {
		t.Fatalf("published bytes = %q", got)
	}
}

// spec: platform-support/windows-rename-refuses-observed-reparse-points
func TestWindowsRenameRefusesJunctions(t *testing.T) {
	root, path := tempRoot(t)
	target := filepath.Join(path, "real")
	junction := filepath.Join(path, "junction")
	mustMkdir(t, target)
	mustWrite(t, filepath.Join(target, "keep.txt"), []byte("target contents"), 0o600)
	windowsfs.MustJunction(t, target, junction)
	mustWrite(t, filepath.Join(path, "ordinary.txt"), []byte("source contents"), 0o600)

	wantErr(t, "rename a directory junction", root.Rename("junction", "moved"), ErrUnsafePath)
	wantErr(t, "rename over a directory junction", root.Rename("ordinary.txt", "junction"), ErrUnsafePath)
	if got, err := os.Readlink(junction); err != nil || got != target {
		t.Fatalf("junction changed: %q, %v", got, err)
	}
	if got := mustRead(t, filepath.Join(target, "keep.txt")); got != "target contents" {
		t.Fatalf("target changed: %q", got)
	}
	if _, err := os.Lstat(filepath.Join(path, "moved")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("refused rename left a destination: %v", err)
	}
	if got := mustRead(t, filepath.Join(path, "ordinary.txt")); got != "source contents" {
		t.Fatalf("regular source changed: %q", got)
	}
	mustWrite(t, filepath.Join(path, "destination.txt"), []byte("old contents"), 0o600)
	mustNoErr(t, "replace an ordinary destination", root.Rename("ordinary.txt", "destination.txt"))
	if got := mustRead(t, filepath.Join(path, "destination.txt")); got != "source contents" {
		t.Fatalf("ordinary destination was not replaced: %q", got)
	}
}

func TestWindowsRenameRefusesFileSymlinks(t *testing.T) {
	root, path := tempRoot(t)
	target := filepath.Join(path, "target.txt")
	alias := filepath.Join(path, "alias.txt")
	mustWrite(t, target, []byte("target contents"), 0o600)
	mustSymlink(t, target, alias)
	mustWrite(t, filepath.Join(path, "ordinary.txt"), []byte("source contents"), 0o600)

	wantErr(t, "rename a file symlink", root.Rename("alias.txt", "moved.txt"), ErrUnsafePath)
	wantErr(t, "rename over a file symlink", root.Rename("ordinary.txt", "alias.txt"), ErrUnsafePath)
	if got, err := os.Readlink(alias); err != nil || got != target {
		t.Fatalf("alias changed: %q, %v", got, err)
	}
	if got := mustRead(t, target); got != "target contents" {
		t.Fatalf("target changed: %q", got)
	}
	if _, err := os.Lstat(filepath.Join(path, "moved.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("refused rename left a destination: %v", err)
	}
	if got := mustRead(t, filepath.Join(path, "ordinary.txt")); got != "source contents" {
		t.Fatalf("regular source changed: %q", got)
	}
	mustNoErr(t, "replace an ordinary destination", root.Rename("ordinary.txt", "target.txt"))
	if got := mustRead(t, target); got != "source contents" {
		t.Fatalf("ordinary destination was not replaced: %q", got)
	}
}

// A one-character destination makes the rename request shorter than
// sizeof(FILE_RENAME_INFORMATION) unless the length is padded.
func TestWindowsPublishToShortNames(t *testing.T) {
	root, path := tempRoot(t)
	staging := stagingDir(t, root, path)
	for _, name := range []string{"a", "ab", "x.y"} {
		mustNoErr(t, "publish to "+name, capture(t, root, name).Publish(staging, stage(t, staging, "bytes for "+name)))
		if got := mustRead(t, filepath.Join(path, name)); got != "bytes for "+name {
			t.Errorf("%s = %q", name, got)
		}
	}
}

// A staging pattern must not smuggle in syntax Windows treats specially: with
// "file:stream" the staged name would create a stream on an existing file
// instead of a new directory entry.
func TestWindowsCreateTempRefusesSpecialPatterns(t *testing.T) {
	root, path := tempRoot(t)
	existing := filepath.Join(path, "existing.txt")
	mustWrite(t, existing, []byte("user data"), 0o600)
	mustWrite(t, existing+":control", []byte("user stream"), 0o600)
	before := windowsFileStreams(t, existing)
	if before[":control:$DATA"] != "user stream" {
		t.Fatalf("stream enumeration missed the control: %v", before)
	}
	for _, pattern := range []string{"existing.txt:stage-*", "stage-*:stream", "nul.*", "stage-*."} {
		file, name, err := root.CreateTemp(pattern)
		if file != nil {
			_ = file.Close()
		}
		wantErr(t, "CreateTemp("+pattern+")", err, ErrUnsafePath)
		if name != "" {
			t.Errorf("CreateTemp(%q) returned the name %q", pattern, name)
		}
	}
	if entries, err := os.ReadDir(path); err != nil || len(entries) != 1 {
		t.Fatalf("a refused pattern left residue: %v %v", entries, err)
	}
	if after := windowsFileStreams(t, existing); !maps.Equal(before, after) {
		t.Fatalf("refused patterns changed streams: before %v, after %v", before, after)
	}
	if got := mustRead(t, existing); got != "user data" {
		t.Fatalf("existing.txt changed: %q", got)
	}
	file, _, err := root.CreateTemp("publish-*") // control
	mustNoErr(t, "control CreateTemp", err)
	_ = file.Close()
}

func windowsFileStreams(t *testing.T, path string) map[string]string {
	t.Helper()
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	first := kernel.NewProc("FindFirstStreamW")
	next := kernel.NewProc("FindNextStreamW")
	name, err := windows.UTF16PtrFromString(path)
	mustNoErr(t, "encode stream path", err)
	var entry struct {
		size int64
		name [296]uint16 // WIN32_FIND_STREAM_DATA.cStreamName
	}
	h, _, err := first.Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&entry)), 0)
	if windows.Handle(h) == windows.InvalidHandle {
		t.Fatalf("enumerate streams: %v", err)
	}
	defer func() { _ = windows.FindClose(windows.Handle(h)) }()
	streams := make(map[string]string)
	for {
		stream := windows.UTF16ToString(entry.name[:])
		streams[stream] = mustRead(t, path+stream)
		ok, _, err := next.Call(h, uintptr(unsafe.Pointer(&entry)))
		if ok == 0 {
			if !errors.Is(err, windows.ERROR_HANDLE_EOF) {
				t.Fatalf("enumerate next stream: %v", err)
			}
			return streams
		}
	}
}

func TestWindowsPublishRefusesChangedDestinations(t *testing.T) {
	for _, c := range []struct {
		name   string
		exists bool
		change func(t *testing.T, path string)
		want   string // destination bytes after the refusal
	}{
		{"replaced after capture", true, func(t *testing.T, p string) {
			settle()
			mustNoErr(t, "remove", os.Remove(filepath.Join(p, "config.yaml")))
			mustWrite(t, filepath.Join(p, "config.yaml"), []byte("concurrent edit"), 0o600)
		}, "concurrent edit"},
		{"edited in place after capture", true, func(t *testing.T, p string) {
			settle()
			mustWrite(t, filepath.Join(p, "config.yaml"), []byte("edited!!"), 0o600)
		}, "edited!!"},
		{"appeared after capture", false, func(t *testing.T, p string) {
			mustWrite(t, filepath.Join(p, "config.yaml"), []byte("appeared"), 0o600)
		}, "appeared"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, path := tempRoot(t)
			if c.exists {
				mustWrite(t, filepath.Join(path, "config.yaml"), []byte("original"), 0o600)
			}
			staging := stagingDir(t, root, path)
			name := stage(t, staging, "published")
			dest := capture(t, root, "config.yaml")
			c.change(t, path)
			wantErr(t, "publish", dest.Publish(staging, name), ErrGenerationConflict)
			if got := mustRead(t, filepath.Join(path, "config.yaml")); got != c.want {
				t.Errorf("the concurrent change was overwritten: %q", got)
			}
			if _, err := os.Stat(filepath.Join(path, "staging", name)); err != nil {
				t.Errorf("the refusal removed the caller's staged file: %v", err)
			}
		})
	}

	t.Run("ancestor renamed and replaced after capture", func(t *testing.T) {
		root, path := tempRoot(t)
		mustMkdir(t, filepath.Join(path, "sub"))
		staging := stagingDir(t, root, path)
		name := stage(t, staging, "published")
		dest := capture(t, root, `sub\config.yaml`)
		mustNoErr(t, "rename ancestor", os.Rename(filepath.Join(path, "sub"), filepath.Join(path, "moved")))
		mustMkdir(t, filepath.Join(path, "sub")) // decoy
		wantErr(t, "publish below a replaced ancestor", dest.Publish(staging, name), ErrGenerationConflict)
		for _, dir := range []string{"sub", "moved"} {
			if entries, err := os.ReadDir(filepath.Join(path, dir)); err != nil || len(entries) != 0 {
				t.Errorf("publish wrote into %s: %v %v", dir, entries, err)
			}
		}
	})
}

func TestWindowsRemoveLeafVerifiesTheCapturedObject(t *testing.T) {
	root, path := tempRoot(t)
	mustWrite(t, filepath.Join(path, "owned.txt"), []byte("owned"), 0o600)
	mustNoErr(t, "remove a captured leaf", capture(t, root, "owned.txt").RemoveLeaf())
	if _, err := os.Stat(filepath.Join(path, "owned.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the leaf survived RemoveLeaf: %v", err)
	}

	swapped := filepath.Join(path, "swapped.txt")
	mustWrite(t, swapped, []byte("captured"), 0o600)
	dest := capture(t, root, "swapped.txt")
	settle()
	mustNoErr(t, "remove", os.Remove(swapped))
	mustWrite(t, swapped, []byte("someone else's file"), 0o600)
	wantErr(t, "RemoveLeaf of a replaced leaf", dest.RemoveLeaf(), ErrGenerationConflict)
	if got := mustRead(t, swapped); got != "someone else's file" {
		t.Fatalf("the replacement was removed: %q", got)
	}
}

func TestWindowsBoundedReadDetectsChange(t *testing.T) {
	root, path := tempRoot(t)
	data := filepath.Join(path, "data.txt")
	mustWrite(t, data, []byte("0123456789"), 0o600)

	got, id, err := root.ReadFile("data.txt", 64)
	if err != nil || string(got) != "0123456789" || id.Size != 10 {
		t.Fatalf("control read: %q %+v %v", got, id, err)
	}
	_, _, err = root.ReadFile("data.txt", 4)
	wantErr(t, "read over the limit", err, ErrTooLarge)

	file, _, err := root.OpenFile("data.txt")
	mustNoErr(t, "OpenFile", err)
	defer func() { _ = file.Close() }()
	_, _, err = readBounded(file, 64, func(*os.File) {
		settle()
		mustWrite(t, data, []byte("ABCDEFGHIJ"), 0o600) // same size
	})
	wantErr(t, "same-size rewrite during read", err, ErrGenerationConflict)
}

func TestWindowsIdentityComesFromTheHandle(t *testing.T) {
	root, path := tempRoot(t)
	mustMkdir(t, filepath.Join(path, "a"))
	mustMkdir(t, filepath.Join(path, "b"))
	mustWrite(t, filepath.Join(path, "a", "f.txt"), []byte("x"), 0o600)

	identity := func(rel string) Identity {
		dir, err := root.OpenPath(rel)
		mustNoErr(t, "OpenPath("+rel+")", err)
		defer func() { _ = dir.Close() }()
		return dir.Identity()
	}
	first, again, other := identity("a"), identity("a"), identity("b")
	if !first.SameObject(again) || first.SameObject(other) {
		t.Fatal("directories must be the same object only when they are")
	}
	if first.Device == 0 || first.Inode == 0 {
		t.Fatalf("handle identity carries no volume or file ID: %+v", first)
	}

	file, id, err := root.OpenFile(`a\f.txt`)
	mustNoErr(t, "OpenFile", err)
	defer func() { _ = file.Close() }()
	if id.Links != 1 || !id.Mode.IsRegular() || id.Size != 1 {
		t.Fatalf("file identity: %+v", id)
	}
	settle()
	mustWrite(t, filepath.Join(path, "a", "f.txt"), []byte("yy"), 0o600)
	after, err := FileIdentity(file)
	mustNoErr(t, "FileIdentity", err)
	if !after.SameObject(id) || after.SameState(id) {
		t.Fatalf("an in-place edit must keep the object and change the state: %+v -> %+v", id, after)
	}
}

func TestWindowsFileInfoIdentityIsWeaker(t *testing.T) {
	_, path := tempRoot(t)
	file := filepath.Join(path, "f.txt")
	mustWrite(t, file, []byte("x"), 0o600)
	identity := func() Identity {
		info := statOf(t, file)
		id, err := FileInfoIdentity(info)
		mustNoErr(t, "FileInfoIdentity", err)
		return id
	}
	before := identity()
	if before.Inode == 0 || before.Size != 1 || !before.Mode.IsRegular() || before.Links != 1 {
		t.Fatalf("FileInfoIdentity: %+v", before)
	}
	settle()
	mustWrite(t, file, []byte("yy"), 0o600)
	if identity().SameState(before) {
		t.Fatal("size and mtime changes must change a FileInfo identity")
	}
}

func TestWindowsNativeRootFollowsTheCapturedDirectory(t *testing.T) {
	parent := t.TempDir()
	original, moved := filepath.Join(parent, "captured"), filepath.Join(parent, "moved")
	mustMkdir(t, original)
	mustWrite(t, filepath.Join(original, "inside.txt"), []byte("captured bytes"), 0o600)
	root, err := OpenDir(original)
	mustNoErr(t, "OpenDir", err)
	defer func() { _ = root.Close() }()

	read := func() string {
		native, err := root.NativeRoot()
		mustNoErr(t, "NativeRoot", err)
		defer func() { _ = native.Close() }()
		data, err := native.ReadFile("inside.txt")
		mustNoErr(t, "read through the native root", err)
		return string(data)
	}
	if got := read(); got != "captured bytes" {
		t.Fatalf("native root read %q", got)
	}
	// After the captured directory moves and a decoy takes its path, the native
	// root is still the captured directory.
	mustNoErr(t, "rename", os.Rename(original, moved))
	mustMkdir(t, original)
	mustWrite(t, filepath.Join(original, "inside.txt"), []byte("decoy bytes"), 0o600)
	if got := read(); got != "captured bytes" {
		t.Fatalf("native root after a swap read %q, want the captured directory's bytes", got)
	}
}

func TestWindowsRootsUnderLongPaths(t *testing.T) {
	deep := t.TempDir()
	for len(deep) < 330 {
		deep = filepath.Join(deep, strings.Repeat("d", 60))
	}
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Skipf("host cannot create paths over the legacy limit: %v", err)
	}
	root, err := OpenDir(deep)
	mustNoErr(t, "OpenDir under a long path", err)
	defer func() { _ = root.Close() }()
	file, name, err := root.CreateTemp("long-*")
	mustNoErr(t, "CreateTemp", err)
	_, err = file.WriteString("deep")
	mustNoErr(t, "write", err)
	_ = file.Close()
	if data, _, err := root.ReadFile(name, 16); err != nil || string(data) != "deep" {
		t.Fatalf("read under a long path: %q %v", data, err)
	}
}

func TestWindowsOpenNoFollowRefusesReparsePointLeaves(t *testing.T) {
	_, path := tempRoot(t)
	mustWrite(t, filepath.Join(path, "ordinary.txt"), []byte("ok"), 0o600)
	mustMkdir(t, filepath.Join(path, "real"))
	windowsfs.MustJunction(t, filepath.Join(path, "real"), filepath.Join(path, "junction"))

	f, err := OpenNoFollow(filepath.Join(path, "ordinary.txt"), os.O_RDONLY, 0)
	mustNoErr(t, "control open", err)
	_ = f.Close()
	f, err = OpenNoFollow(filepath.Join(path, "real"), os.O_RDONLY, 0)
	mustNoErr(t, "control open real directory", err)
	mustNoErr(t, "close real directory", f.Close())
	f, err = OpenNoFollow(filepath.Join(path, "junction"), os.O_RDONLY, 0)
	if f != nil {
		_ = f.Close()
	}
	wantErr(t, "open of a junction", err, ErrLink)
	t.Run("synthetic reparse point", func(t *testing.T) {
		stub := filepath.Join(path, "stub.txt")
		mustUnhandledReparsePoint(t, stub, false)
		for _, flag := range []int{os.O_RDONLY, os.O_RDWR | os.O_CREATE} {
			f, err := OpenNoFollow(stub, flag, 0o600)
			if f != nil {
				_ = f.Close()
			}
			wantErr(t, "open of a reparse-point file", err, ErrLink)
		}
	})
	// O_TRUNC is not supported on Windows, so it is refused, not ignored.
	if f, err := OpenNoFollow(filepath.Join(path, "ordinary.txt"), os.O_RDWR|os.O_TRUNC, 0); err == nil {
		_ = f.Close()
		t.Fatal("OpenNoFollow accepted O_TRUNC")
	}
	if got := mustRead(t, filepath.Join(path, "ordinary.txt")); got != "ok" {
		t.Fatalf("a refused open changed the file: %q", got)
	}
}

func TestWindowsSyncDirectoryRelative(t *testing.T) {
	path := t.TempDir()
	t.Chdir(path)
	mustNoErr(t, "sync absolute directory", SyncDirectory(path))
	mustNoErr(t, "sync relative directory", SyncDirectory("."))
	mustWrite(t, filepath.Join(path, "file.txt"), []byte("not a directory"), 0o600)
	if err := SyncDirectory("file.txt"); err == nil {
		t.Fatal("SyncDirectory accepted a regular file")
	}
}

func TestWindowsOpenNoFollowCreationMode(t *testing.T) {
	root := t.TempDir()
	for _, mode := range []os.FileMode{0o444, 0o600} {
		path := filepath.Join(root, "new.txt")
		f, err := OpenNoFollow(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, mode)
		mustNoErr(t, "create file", err)
		mustNoErr(t, "close created file", f.Close())
		info, err := os.Stat(path)
		mustNoErr(t, "stat created file", err)
		if got, want := info.Mode().Perm()&0o200, mode&0o200; got != want {
			t.Errorf("creation mode %04o: write bit = %04o, want %04o", mode, got, want)
		}
		mustNoErr(t, "make file removable", os.Chmod(path, 0o600))
		mustNoErr(t, "remove created file", os.Remove(path))
	}
}

func TestWindowsPathHelpersAcceptForwardSlashes(t *testing.T) {
	path := filepath.ToSlash(filepath.Join(t.TempDir(), "payload.txt"))
	mustWrite(t, path, []byte("data"), 0o600)
	file, err := OpenNoFollow(path, os.O_RDONLY, 0)
	mustNoErr(t, "open slash-separated path", err)
	defer func() { _ = file.Close() }()
	want, err := FileIdentity(file)
	mustNoErr(t, "inspect open file", err)
	for _, inspect := range []func(string) (Identity, error){StatIdentity, LstatIdentity} {
		got, err := inspect(path)
		mustNoErr(t, "inspect slash-separated path", err)
		if !got.SameState(want) {
			t.Fatalf("identity = %+v, want %+v", got, want)
		}
	}
}

func TestWindowsRestoreReadOnlyPreservesCurrentAttributes(t *testing.T) {
	root, _ := tempRoot(t)
	file, _, err := root.CreateTemp("attrs-*")
	mustNoErr(t, "create staged file", err)
	defer func() { _ = file.Close() }()
	handle := handleOf(file)
	mustNoErr(t, "simulate an unrelated attribute update", setFileAttributes(handle, windows.FILE_ATTRIBUTE_HIDDEN))
	mustNoErr(t, "restore readonly", restoreReadOnly(handle))
	info, err := fileInformation(handle)
	mustNoErr(t, "inspect restored attributes", err)
	const want = windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_READONLY
	if info.FileAttributes&want != want {
		t.Fatalf("expected hidden and readonly, attributes = %#x", info.FileAttributes)
	}
	mustNoErr(t, "make staged file writable for cleanup", setFileAttributes(handle, windows.FILE_ATTRIBUTE_NORMAL))
}

func TestWindowsPublishReadOnlyStagedFile(t *testing.T) {
	root, path := tempRoot(t)
	staged, name, err := root.CreateTemp("publish-*")
	mustNoErr(t, "create temp", err)
	const payload = "read-only staged payload\n"
	if _, err := staged.WriteString(payload); err != nil {
		_ = staged.Close()
		t.Fatal(err)
	}
	mustNoErr(t, "close staged", staged.Close())
	stagedPath := filepath.Join(path, name)
	mustNoErr(t, "mark staged readonly", os.Chmod(stagedPath, 0o444))
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(path, "target.txt"), 0o600); _ = os.Chmod(stagedPath, 0o600) })

	dest, err := CaptureDestination(root, "target.txt", LinkPolicyRepository)
	mustNoErr(t, "capture destination", err)
	defer func() { _ = dest.Close() }()
	mustNoErr(t, "publish readonly staged file", dest.Publish(root, name))

	if got := mustRead(t, filepath.Join(path, "target.txt")); got != payload {
		t.Fatalf("published bytes = %q, want %q", got, payload)
	}
	info, err := os.Lstat(filepath.Join(path, "target.txt"))
	mustNoErr(t, "stat published target", err)
	if info.Mode().Perm()&0o222 != 0 {
		t.Fatalf("published file lost readonly mode: %04o", info.Mode().Perm())
	}
}
