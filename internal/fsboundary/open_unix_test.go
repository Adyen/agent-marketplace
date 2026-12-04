//go:build unix

package fsboundary

import (
	"os"
	"path/filepath"
	"testing"
)

// spec: platform-support/trailing-slashes-do-not-follow-the-final-symlink
func TestOpenNoFollowRefusesDirectorySymlinkWithTrailingSlash(t *testing.T) {
	_, path := tempRoot(t)
	dir := filepath.Join(path, "real")
	link := filepath.Join(path, "alias")
	regular := filepath.Join(path, "regular.txt")
	mustNoErr(t, "create directory", os.Mkdir(dir, 0o700))
	mustWrite(t, filepath.Join(dir, "keep.txt"), []byte("target contents"), 0o600)
	mustWrite(t, regular, []byte("regular contents"), 0o600)
	mustSymlink(t, dir, link)
	if got := mustRead(t, filepath.Join(link, "keep.txt")); got != "target contents" {
		t.Fatalf("alias fixture does not lead to the target: %q", got)
	}

	for name, open := range map[string]func(string, int, os.FileMode) (*os.File, error){
		"blocking":    OpenNoFollow,
		"nonblocking": OpenNoFollowNonblocking,
	} {
		t.Run(name, func(t *testing.T) {
			for _, ordinary := range []string{dir + "/", "/"} {
				f, err := open(ordinary, os.O_RDONLY, 0)
				mustNoErr(t, "open a real directory", err)
				info, err := f.Stat()
				mustNoErr(t, "stat opened directory", err)
				mustNoErr(t, "close opened directory", f.Close())
				if !info.IsDir() {
					t.Fatal("did not open a directory")
				}
			}

			for _, flag := range []int{os.O_RDONLY, os.O_RDWR | os.O_CREATE} {
				f, err := open(link+"//", flag, 0o600)
				if f != nil {
					_ = f.Close()
				}
				wantErr(t, "open a directory symlink with trailing slashes", err, ErrLink)
			}

			for _, tc := range []struct {
				path string
				flag int
			}{
				{path: regular, flag: os.O_RDWR | os.O_TRUNC},
				{path: filepath.Join(path, "missing"), flag: os.O_RDWR | os.O_CREATE},
				{path: dir, flag: os.O_RDONLY | os.O_CREATE},
			} {
				f, err := open(tc.path+"/", tc.flag, 0o600)
				if f != nil {
					_ = f.Close()
				}
				if err == nil {
					t.Errorf("opened %s with incompatible flags %#x and trailing slash", tc.path, tc.flag)
				}
			}
		})
	}

	if _, err := os.Lstat(filepath.Join(path, "missing")); !os.IsNotExist(err) {
		t.Fatalf("a refused open left a file: %v", err)
	}
	if got := mustRead(t, regular); got != "regular contents" {
		t.Fatalf("a refused open changed the regular file: %q", got)
	}
	if target, err := os.Readlink(link); err != nil || target != dir {
		t.Fatalf("symlink changed: %q, %v", target, err)
	}
	if got := mustRead(t, filepath.Join(dir, "keep.txt")); got != "target contents" {
		t.Fatalf("target changed: %q", got)
	}
	entries, err := os.ReadDir(dir)
	mustNoErr(t, "inspect target", err)
	if len(entries) != 1 || entries[0].Name() != "keep.txt" {
		t.Fatalf("target contains unexpected entries: %v", entries)
	}
}
