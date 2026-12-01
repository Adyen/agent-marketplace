//go:build unix

package fsboundary

import "testing"

func TestOwnedPrivatelyUsesCurrentPermissions(t *testing.T) {
	root, _ := tempRoot(t)
	mustNoErr(t, "create private directory", root.Mkdir("private", 0o700))
	dir, err := root.OpenPath("private")
	mustNoErr(t, "open private directory", err)
	defer func() { _ = dir.Close() }()
	private, err := dir.OwnedPrivately()
	if err != nil || !private {
		t.Fatalf("0700 directory: private = %v, err = %v", private, err)
	}
	mustNoErr(t, "make directory world-readable", dir.Chmod(0o755))
	private, err = dir.OwnedPrivately()
	if err != nil || private {
		t.Fatalf("0755 directory: private = %v, err = %v", private, err)
	}
}
