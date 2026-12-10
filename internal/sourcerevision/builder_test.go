package sourcerevision

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestBuildRejectsTraversalAndSymlinkEscape(t *testing.T) {
	snapshot := t.TempDir()
	outside := t.TempDir()
	writeFixture(t, filepath.Join(snapshot, "safe", ".factory", "skills", "ok", "SKILL.md"), "---\nname: ok\n---\nbody\n")

	t.Run("lexical root traversal", func(t *testing.T) {
		_, err := Build(Input{SnapshotRoot: snapshot, RootPath: "../" + filepath.Base(outside), SourceHarness: "factory"})
		if !errors.Is(err, ErrPathEscape) {
			t.Fatalf("Build error = %v, want ErrPathEscape", err)
		}
	})

	t.Run("root symlink escape", func(t *testing.T) {
		if err := os.Symlink(outside, filepath.Join(snapshot, "escaped")); err != nil {
			t.Fatal(err)
		}
		_, err := Build(Input{SnapshotRoot: snapshot, RootPath: "escaped", SourceHarness: "factory"})
		if !errors.Is(err, ErrPathEscape) {
			t.Fatalf("Build error = %v, want ErrPathEscape", err)
		}
	})

	t.Run("nested symlink escape", func(t *testing.T) {
		if err := os.Symlink(outside, filepath.Join(snapshot, "safe", "outside-link")); err != nil {
			t.Fatal(err)
		}
		_, err := Build(Input{SnapshotRoot: snapshot, RootPath: "safe", SourceHarness: "factory"})
		if !errors.Is(err, ErrPathEscape) {
			t.Fatalf("Build error = %v, want ErrPathEscape", err)
		}
	})

	// spec: registry-symlink-containment/narrowed-source-root-excludes-unsafe-symlink
	t.Run("unsafe symlink outside configured root is ignored", func(t *testing.T) {
		root := filepath.Join(snapshot, "scoped")
		writeFixture(t, filepath.Join(root, ".factory", "skills", "ok", "SKILL.md"), "---\nname: ok\n---\nbody\n")
		if err := os.MkdirAll(filepath.Join(snapshot, ".factory"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("/nonexistent/settings.json", filepath.Join(snapshot, ".factory", "settings.json")); err != nil {
			t.Fatal(err)
		}
		if _, err := Build(Input{SnapshotRoot: snapshot, RootPath: "scoped", SourceHarness: "factory"}); err != nil {
			t.Fatalf("Build(scoped root) error = %v", err)
		}
		_, err := Build(Input{SnapshotRoot: snapshot, SourceHarness: "factory"})
		if !errors.Is(err, ErrPathEscape) {
			t.Fatalf("Build(repository root) error = %v, want ErrPathEscape", err)
		}
		for _, want := range []string{`".factory/settings.json"`, `"/nonexistent/settings.json"`, "remove it from the registry"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("Build error %q does not mention %s", err, want)
			}
		}
	})

	// spec: registry-symlink-containment/selected-unsafe-symlink-identifies-remediation
	t.Run("in-root unsafe symlink error identifies remediation", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			link   string
			target string
		}{
			{name: "dangling", link: "dangling-link", target: "/nonexistent/.factory/settings.json"},
			{name: "escaping", link: "escape-link", target: outside},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fresh := t.TempDir()
				root := filepath.Join(fresh, "diag")
				writeFixture(t, filepath.Join(root, ".factory", "skills", "ok", "SKILL.md"), "---\nname: ok\n---\nbody\n")
				if err := os.Symlink(tc.target, filepath.Join(root, tc.link)); err != nil {
					t.Fatal(err)
				}
				_, err := Build(Input{SnapshotRoot: fresh, RootPath: "diag", SourceHarness: "factory"})
				if !errors.Is(err, ErrPathEscape) {
					t.Fatalf("Build error = %v, want ErrPathEscape", err)
				}
				if tc.name == "dangling" && !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("Build error = %v, want os.ErrNotExist cause", err)
				}
				for _, want := range []string{`"diag/` + tc.link + `"`, strconv.Quote(tc.target), `"diag"`, "narrow the registry entry's path"} {
					if !strings.Contains(err.Error(), want) {
						t.Fatalf("Build error %q does not mention %s", err, want)
					}
				}
			})
		}
	})

	t.Run("nested symlink cannot widen configured root", func(t *testing.T) {
		root := filepath.Join(snapshot, "narrow")
		writeFixture(t, filepath.Join(root, ".factory", "skills", "ok", "SKILL.md"), "---\nname: ok\n---\nbody\n")
		if err := os.Symlink(filepath.Join(snapshot, "safe"), filepath.Join(root, "sibling-link")); err != nil {
			t.Fatal(err)
		}
		_, err := Build(Input{SnapshotRoot: snapshot, RootPath: "narrow", SourceHarness: "factory"})
		if !errors.Is(err, ErrPathEscape) {
			t.Fatalf("Build error = %v, want ErrPathEscape", err)
		}
	})
}

func writeFixture(tb testing.TB, name, content string) {
	tb.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		tb.Fatal(err)
	}
}
