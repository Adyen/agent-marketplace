package destinationpath

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/testutil/windowsfs"
)

// spec: platform-support/machine-harness-root-alias-is-refused
func TestWindowsMachineHarnessRootJunctionIsRefused(t *testing.T) {
	// Check both Go modes. A junction can be reported as a symlink or as an
	// irregular entry, but neither may be used as the capture scope itself.
	for _, tc := range []struct {
		mode     string
		wantLink bool
	}{
		{mode: "winsymlink=0", wantLink: true},
		{mode: "winsymlink=1"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("GODEBUG", tc.mode)
			assertMachineHarnessRootAliasRefused(t, func(t *testing.T, target, root string) {
				windowsfs.MustJunction(t, target, root)
				info, err := os.Lstat(root)
				if err != nil || (info.Mode()&os.ModeSymlink != 0) != tc.wantLink {
					t.Fatalf("unexpected fixture classification: %v, %v", info, err)
				}
			})
		})
	}
}

func TestWindowsMachineHarnessRootSymlinkIsRefused(t *testing.T) {
	assertMachineHarnessRootAliasRefused(t, func(t *testing.T, target, root string) {
		if err := os.Symlink(target, root); err != nil {
			if errors.Is(err, os.ErrPermission) || errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) {
				t.Skipf("directory symlinks unavailable: %v", err)
			}
			t.Fatal(err)
		}
	})
}

func assertMachineHarnessRootAliasRefused(t *testing.T, makeAlias func(*testing.T, string, string)) {
	t.Helper()
	home, target := t.TempDir(), t.TempDir()
	root := filepath.Join(home, ".harness")
	marker := filepath.Join(target, "keep.txt")
	if err := os.WriteFile(marker, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	makeAlias(t, target, root)
	if got, err := os.ReadFile(filepath.Join(root, "keep.txt")); err != nil || string(got) != "untouched" {
		t.Fatalf("alias fixture does not lead to the target: %q, %v", got, err)
	}

	for _, tc := range []struct {
		name       string
		home       string
		root       string
		directHome string
	}{
		{name: "below home", home: home, root: root, directHome: home},
		{name: "root is home", home: root, root: root, directHome: target},
		{name: "root is home with trailing separator", home: root, root: root + string(filepath.Separator), directHome: target},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, create := range []bool{false, true} {
				// Control: use the same target path directly, including
				// the case where the machine home and root are identical.
				dir, err := CaptureDestinationPath(true, "", tc.directHome, target, ".", create)
				if err != nil || dir == nil {
					t.Fatalf("direct root was not admitted (create=%v): %v, %v", create, dir, err)
				}
				if err := dir.Close(); err != nil {
					t.Fatal(err)
				}
				dir, err = CaptureDestinationPath(true, "", tc.home, tc.root, ".", create)
				if dir != nil {
					_ = dir.Close()
				}
				if dir != nil || !errors.Is(err, fsboundary.ErrUnsafePath) {
					t.Errorf("alias capture (create=%v): got %v, %v; want unsafe path", create, dir, err)
				}
			}
			dir, err := CaptureDestinationPath(true, "", tc.home, tc.root, "output", true)
			if dir != nil {
				_ = dir.Close()
			}
			if dir != nil || !errors.Is(err, fsboundary.ErrUnsafePath) {
				t.Errorf("alias output capture: got %v, %v; want unsafe path", dir, err)
			}
		})
	}
	if got, err := os.Readlink(root); err != nil || got != target {
		t.Fatalf("root alias changed: %q, %v", got, err)
	}
	if got, err := os.ReadFile(marker); err != nil || string(got) != "untouched" {
		t.Fatalf("target changed: %q, %v", got, err)
	}
	if entries, err := os.ReadDir(target); err != nil || len(entries) != 1 || entries[0].Name() != "keep.txt" {
		t.Fatalf("target contains unexpected entries: %v, %v", entries, err)
	}
}
