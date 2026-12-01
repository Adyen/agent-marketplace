package scripts

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrackedShellScriptsHaveLFIndexEntries(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); errors.Is(err, os.ErrNotExist) {
		t.Skip("git index unavailable without .git")
	}
	cmd := exec.Command("git", "ls-files", "--eol", "--", "*.sh", "Makefile")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git ls-files --eol: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 {
		t.Fatal("expected tracked shell scripts or Makefile")
	}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		meta, file, ok := strings.Cut(line, "\t")
		if !ok {
			t.Fatalf("unexpected git ls-files --eol line %q", line)
		}
		if !strings.Contains(meta, "i/lf") {
			t.Errorf("%s has non-LF index line endings: %q", file, meta)
		}
		if !strings.Contains(meta, "eol=lf") {
			t.Errorf("%s is missing eol=lf in .gitattributes: %q", file, meta)
		}
	}
}
