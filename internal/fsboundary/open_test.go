package fsboundary

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenNoFollowOpensRegularFiles(t *testing.T) {
	_, path := tempRoot(t)
	file := filepath.Join(path, "data.txt")
	mustWrite(t, file, []byte("hello"), 0o600)

	for name, open := range map[string]func(string, int, os.FileMode) (*os.File, error){
		"blocking":    OpenNoFollow,
		"nonblocking": OpenNoFollowNonblocking,
	} {
		t.Run(name, func(t *testing.T) {
			f, err := open(file, os.O_RDONLY, 0)
			mustNoErr(t, "open", err)
			defer func() { _ = f.Close() }()
			mustNoErr(t, "restore blocking", RestoreBlocking(f))
			if data, err := io.ReadAll(f); err != nil || string(data) != "hello" {
				t.Fatalf("read = %q, %v", data, err)
			}
		})
	}

	_, err := OpenNoFollow(filepath.Join(path, "missing.txt"), os.O_RDONLY, 0)
	wantErr(t, "open of a missing file", err, fs.ErrNotExist)
}

func TestOpenNoFollowCreatesExclusivelyAndAppends(t *testing.T) {
	_, path := tempRoot(t)
	file := filepath.Join(path, "created.txt")

	f, err := OpenNoFollow(file, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	mustNoErr(t, "exclusive create", err)
	_, err = f.WriteString("one")
	mustNoErr(t, "write", err)
	mustNoErr(t, "close", f.Close())

	_, err = OpenNoFollow(file, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	wantErr(t, "exclusive create of an existing file", err, fs.ErrExist)

	f, err = OpenNoFollow(file, os.O_WRONLY|os.O_APPEND, 0)
	mustNoErr(t, "append open", err)
	_, err = f.WriteString("two")
	mustNoErr(t, "append write", err)
	mustNoErr(t, "close", f.Close())
	if got := mustRead(t, file); got != "onetwo" {
		t.Fatalf("file = %q, want onetwo", got)
	}
}

func TestOpenNoFollowRefusesSymlinks(t *testing.T) {
	_, path := tempRoot(t)
	target, link := filepath.Join(path, "target.txt"), filepath.Join(path, "link.txt")
	mustWrite(t, target, []byte("target bytes"), 0o600)
	mustSymlink(t, target, link)
	if data, err := os.ReadFile(link); err != nil || string(data) != "target bytes" {
		t.Fatalf("symlink control: %q %v", data, err)
	}
	for _, flag := range []int{os.O_RDONLY, os.O_RDWR | os.O_CREATE} {
		f, err := OpenNoFollow(link, flag, 0o600)
		if f != nil {
			_ = f.Close()
		}
		wantErr(t, "open of a symlink", err, ErrLink)
	}
	f, err := OpenNoFollowNonblocking(link, os.O_RDONLY, 0)
	if f != nil {
		_ = f.Close()
	}
	wantErr(t, "nonblocking open of a symlink", err, ErrLink)
	if got := mustRead(t, target); got != "target bytes" {
		t.Fatalf("the target changed: %q", got)
	}
}

func TestStatIdentityNamesTheObject(t *testing.T) {
	_, path := tempRoot(t)
	a, b, other := filepath.Join(path, "a.txt"), filepath.Join(path, "b.txt"), filepath.Join(path, "other.txt")
	mustWrite(t, a, []byte("one"), 0o600)
	mustWrite(t, other, []byte("two"), 0o600)
	mustNoErr(t, "hard link", os.Link(a, b))

	idA, err := StatIdentity(a)
	mustNoErr(t, "StatIdentity(a)", err)
	idB, err := StatIdentity(b)
	mustNoErr(t, "StatIdentity(b)", err)
	idOther, err := StatIdentity(other)
	mustNoErr(t, "StatIdentity(other)", err)
	if !idA.SameObject(idB) {
		t.Errorf("two names of one file must be the same object: %+v vs %+v", idA, idB)
	}
	if idA.SameObject(idOther) {
		t.Errorf("different files must be different objects: %+v vs %+v", idA, idOther)
	}
	if idA.Inode == 0 || idA.Links != 2 {
		t.Errorf("identity lacks a file ID or link count: %+v", idA)
	}
	lstat, err := LstatIdentity(a)
	mustNoErr(t, "LstatIdentity", err)
	if !lstat.SameObject(idA) {
		t.Errorf("Lstat of a regular file must match Stat: %+v vs %+v", lstat, idA)
	}
	_, err = StatIdentity(filepath.Join(path, "missing"))
	wantErr(t, "StatIdentity of a missing path", err, fs.ErrNotExist)
}

func TestStatIdentityFollowsLinksAndLstatDoesNot(t *testing.T) {
	_, path := tempRoot(t)
	target, link := filepath.Join(path, "target.txt"), filepath.Join(path, "link.txt")
	mustWrite(t, target, []byte("x"), 0o600)
	mustSymlink(t, target, link)
	followed, err := StatIdentity(link)
	mustNoErr(t, "StatIdentity(link)", err)
	direct, err := StatIdentity(target)
	mustNoErr(t, "StatIdentity(target)", err)
	own, err := LstatIdentity(link)
	mustNoErr(t, "LstatIdentity(link)", err)
	if !followed.SameObject(direct) {
		t.Error("StatIdentity must follow the link to its target")
	}
	if own.SameObject(direct) {
		t.Error("LstatIdentity must describe the link itself, not its target")
	}
}

func TestPathOwnedByCurrentUser(t *testing.T) {
	_, path := tempRoot(t)
	file := filepath.Join(path, "mine.txt")
	mustWrite(t, file, []byte("x"), 0o600)
	for _, p := range []string{file, path} {
		owned, err := PathOwnedByCurrentUser(p)
		mustNoErr(t, "PathOwnedByCurrentUser("+p+")", err)
		if !owned {
			t.Errorf("%s is created by this process and must count as owned", p)
		}
	}
	// Control: a system location the user does not own must not.
	system := systemOwnedPath(t)
	owned, err := PathOwnedByCurrentUser(system)
	mustNoErr(t, "PathOwnedByCurrentUser("+system+")", err)
	if owned {
		t.Errorf("%s is owned by the system and must not count as owned by this user", system)
	}
	_, err = PathOwnedByCurrentUser(filepath.Join(path, "missing"))
	if err == nil {
		t.Error("a missing path must report an error, not an answer")
	}
}

func TestDirRenameReplacesAndNoReplaceRefuses(t *testing.T) {
	root, path := tempRoot(t)
	read := func(name string) string { return mustRead(t, filepath.Join(path, name)) }
	mustWrite(t, filepath.Join(path, "a.txt"), []byte("from a"), 0o600)
	mustWrite(t, filepath.Join(path, "b.txt"), []byte("from b"), 0o600)

	// RenameNoReplace refuses to clobber, and leaves both names as they were.
	wantErr(t, "RenameNoReplace onto an existing name", root.RenameNoReplace("a.txt", "b.txt"), fs.ErrExist)
	if read("a.txt") != "from a" || read("b.txt") != "from b" {
		t.Fatal("a refused no-replace rename changed a file")
	}
	// It moves to a free name.
	mustNoErr(t, "RenameNoReplace to a free name", root.RenameNoReplace("a.txt", "c.txt"))
	if read("c.txt") != "from a" {
		t.Fatalf("c.txt = %q", read("c.txt"))
	}
	if _, err := os.Stat(filepath.Join(path, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("a.txt survived the rename: %v", err)
	}
	// Rename replaces.
	mustNoErr(t, "Rename over an existing name", root.Rename("c.txt", "b.txt"))
	if read("b.txt") != "from a" {
		t.Fatalf("b.txt = %q, want the renamed bytes", read("b.txt"))
	}
	wantErr(t, "Rename of a missing name", root.Rename("missing.txt", "x.txt"), fs.ErrNotExist)
	// Names are single components.
	wantErr(t, "Rename with a separator", root.Rename("b.txt", "sub/b.txt"), ErrUnsafePath)
	wantErr(t, "Rename with a dot name", root.Rename("..", "x"), ErrUnsafePath)
}
