package config

import (
	"os"
	"path/filepath"
	"testing"
)

func mustMkdirAll(t *testing.T, path string) {
	t.Helper()

	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("expected mkdir %q to succeed: %v", path, err)
	}
}

func withWorkingDir(t *testing.T, dir string) {
	t.Helper()

	originalDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("expected getwd to succeed: %v", err)
	}

	if err := os.Chdir(dir); err != nil {
		t.Fatalf("expected chdir to %q to succeed: %v", dir, err)
	}

	t.Cleanup(func() {
		if err := os.Chdir(originalDir); err != nil {
			t.Fatalf("expected restore cwd to %q to succeed: %v", originalDir, err)
		}
	})
}

func canonicalPath(t *testing.T, path string) string {
	t.Helper()

	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return filepath.Clean(path)
	}

	return filepath.Clean(resolved)
}

// A config root that does not exist yet must get one canonical name however
// many of its directories are missing, so staged edits, the loader, and lock
// reconciliation agree on it. The home here is reached through a symlink, as
// it is under macOS /tmp and /var.
// spec: config-mutation/user-scope-install-creates-a-missing-user-root
func TestCanonicalConfigPathTolerateMissingResolvesTheDeepestExistingAncestor(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	resolvedReal, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, want string }{
		{filepath.Join(link, "config.yaml"), filepath.Join(resolvedReal, "config.yaml")},
		{filepath.Join(link, ".agents", "config.yaml"), filepath.Join(resolvedReal, ".agents", "config.yaml")},
		{filepath.Join(link, "a", "b", "config.yaml"), filepath.Join(resolvedReal, "a", "b", "config.yaml")},
	} {
		got, err := canonicalConfigPathTolerateMissing(tc.path)
		if err != nil || got != tc.want {
			t.Fatalf("canonicalConfigPathTolerateMissing(%q) = %q, %v; want %q", tc.path, got, err, tc.want)
		}
		if err := os.MkdirAll(filepath.Dir(tc.path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(tc.path, []byte("apiVersion: agent-marketplace/v4\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		existing, err := canonicalConfigPath(tc.path)
		if err != nil || existing != got {
			t.Fatalf("name after creating %q = %q, %v; want the pre-creation name %q", tc.path, existing, err, got)
		}
	}
}
