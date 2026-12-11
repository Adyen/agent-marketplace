package materialize

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// spec: materialization/portable-tree-publication-preserves-replacement-generation
func TestPortableTreeReadOnlyModes(t *testing.T) {
	for _, rootMode := range []os.FileMode{0o555, 0o500, 0o510} {
		for _, nestedMode := range []os.FileMode{0o755, 0o555, 0o500, 0o510} {
			t.Run(fmt.Sprintf("%04o/%04o", rootMode, nestedMode), func(t *testing.T) {
				source := portableModeSource(t, rootMode, nestedMode)
				destination := filepath.Join(t.TempDir(), "published")
				resetPortableModeTreeOnCleanup(t, destination)
				if err := publishPortableTree(source, destination, nil, "", nil); err != nil {
					t.Fatalf("read-only source publication (uid %d): %v", os.Geteuid(), err)
				}
				assertPortableModeTree(t, destination, rootMode, nestedMode, "original payload")
				assertPortableModeTree(t, source, rootMode, nestedMode, "original payload")
				assertNoPortableTreeStage(t, filepath.Dir(destination))
			})
		}
	}
}

func portableModeSource(t *testing.T, rootMode, nestedMode os.FileMode) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "nested", "deeper"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"SKILL.md": "original payload", "nested/deeper/data.txt": "nested bytes", "nested/run.sh": "#!/bin/sh\nexit 0\n"} {
		mode := os.FileMode(0o444)
		if name == "nested/run.sh" {
			mode = 0o751
		}
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(file, mode); err != nil {
			t.Fatal(err)
		}
	}
	for name, mode := range map[string]os.FileMode{".": rootMode, "nested": nestedMode, "nested/deeper": 0o555} {
		if err := os.Chmod(filepath.Join(root, filepath.FromSlash(name)), mode); err != nil {
			t.Fatal(err)
		}
	}
	resetPortableModeTreeOnCleanup(t, root)
	return root
}

func resetPortableModeTreeOnCleanup(t *testing.T, root string) {
	t.Helper()
	t.Cleanup(func() {
		for _, name := range []string{".", "nested", "nested/deeper"} {
			if err := os.Chmod(filepath.Join(root, filepath.FromSlash(name)), 0o700); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Error(err)
			}
		}
	})
}

func assertPortableModeTree(t *testing.T, root string, rootMode, nestedMode os.FileMode, body string) {
	t.Helper()
	for name, mode := range map[string]os.FileMode{".": rootMode, "nested": nestedMode, "nested/deeper": 0o555, "SKILL.md": 0o444, "nested/deeper/data.txt": 0o444, "nested/run.sh": 0o751} {
		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("%s mode: %v, want %04o", name, info, mode)
		}
	}
	assertCleanupBytes(t, filepath.Join(root, "SKILL.md"), body)
	assertCleanupBytes(t, filepath.Join(root, "nested", "deeper", "data.txt"), "nested bytes")
	assertCleanupBytes(t, filepath.Join(root, "nested", "run.sh"), "#!/bin/sh\nexit 0\n")
}

func assertNoPortableTreeStage(t *testing.T, parent string) {
	t.Helper()
	if stages, err := filepath.Glob(filepath.Join(parent, ".agent-marketplace-portable-tree-*")); err != nil || len(stages) != 0 {
		t.Fatalf("owned stage residue: %v %v", stages, err)
	}
}
