package cache

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// spec: registry-symlink-containment/snapshot-tracked-tree-is-altered
func TestExactGitRejectsMismatchAndTampering(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := newExactGitRepository(t, "sha1")
	canonical := "https://example.invalid/team/tamper"
	oid := resolveExactGitRefForTest(t, canonical, repo, "main")
	path, err := AcquireExactGit(canonical, repo, oid)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(path, "resource.txt"), []byte("tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenExactGit(canonical, oid); !errors.Is(err, ErrExactGitSnapshotUntrusted) {
		t.Fatalf("OpenExactGit(tampered) error = %v, want ErrExactGitSnapshotUntrusted", err)
	}

	wrong, _ := ParseGitOID("sha1:" + strings.Repeat("e", 40))
	if _, err := AcquireExactGit(canonical, repo, wrong); err == nil {
		t.Fatal("AcquireExactGit accepted unavailable exact OID")
	}
	if _, err := os.Lstat(exactGitSnapshotPath(canonical, wrong)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed acquisition published snapshot: %v", err)
	}
	stages, err := filepath.Glob(filepath.Join(exactGitRoot(), "snapshots", ".snapshot-stage-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 0 {
		t.Fatalf("failed acquisition left staging directories: %v", stages)
	}
}

// Symlink safety is enforced per configured root by sourcerevision; an unsafe
// link elsewhere in the repository must not make the whole snapshot unusable.
// spec: registry-symlink-containment/snapshot-contains-unselected-unsafe-symlinks
func TestExactGitAcquiresSnapshotWithEscapingOrDanglingSymlink(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := newExactGitRepository(t, "sha1")
	work := filepath.Join(filepath.Dir(repo), "work")
	if err := os.Symlink("../outside", filepath.Join(work, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/nonexistent/.factory/settings.json", filepath.Join(work, "dangling")); err != nil {
		t.Fatal(err)
	}
	gitTest(t, work, "add", "escape", "dangling")
	gitTest(t, work, "commit", "-m", "symlink")
	gitTest(t, work, "push", "origin", "HEAD:main")

	canonical := "https://example.invalid/symlink"
	oid := resolveExactGitRefForTest(t, canonical, repo, "main")
	if _, err := AcquireExactGit(canonical, repo, oid); err != nil {
		t.Fatalf("AcquireExactGit(unsafe symlink outside any root): %v", err)
	}
	if _, err := AcquireExactGit(canonical, repo, oid); err != nil {
		t.Fatalf("AcquireExactGit(reuse snapshot): %v", err)
	}
}

func resolveExactGitRefForTest(t testing.TB, canonical, repo, ref string) GitOID {
	t.Helper()
	oid, err := ResolveExactGitRef(canonical, repo, ref)
	if err != nil {
		t.Fatalf("ResolveExactGitRef: %v", err)
	}
	return oid
}

func newExactGitRepository(t testing.TB, algorithm string) string {
	t.Helper()
	root := t.TempDir()
	bare := filepath.Join(root, "remote.git")
	work := filepath.Join(root, "work")
	gitTest(t, "", "init", "--bare", "--object-format="+algorithm, bare)
	gitTest(t, "", "-C", bare, "config", "receive.autogc", "false")
	gitTest(t, "", "-C", bare, "config", "maintenance.auto", "false")
	gitTest(t, "", "init", "--object-format="+algorithm, work)
	gitTest(t, work, "config", "user.email", "test@example.invalid")
	gitTest(t, work, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(work, "resource.txt"), []byte("first\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTest(t, work, "add", "resource.txt")
	gitTest(t, work, "commit", "-m", "first")
	gitTest(t, work, "remote", "add", "origin", bare)
	gitTest(t, work, "push", "origin", "HEAD:main")
	return bare
}

func commitExactGitFile(t testing.TB, bare, content string) string {
	t.Helper()
	work := filepath.Join(filepath.Dir(bare), "work")
	if err := os.WriteFile(filepath.Join(work, "resource.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTest(t, work, "add", "resource.txt")
	gitTest(t, work, "commit", "-m", strings.TrimSpace(content))
	gitTest(t, work, "push", "origin", "HEAD:main")
	return strings.TrimSpace(gitTest(t, work, "rev-parse", "HEAD"))
}

func gitTest(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func assertExactHead(t testing.TB, root, want string) {
	t.Helper()
	if got := strings.TrimSpace(gitTest(t, root, "rev-parse", "HEAD")); got != want {
		t.Fatalf("HEAD = %q, want %q", got, want)
	}
}
