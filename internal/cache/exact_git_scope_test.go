package cache

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func acquireScopedSnapshot(t *testing.T, ctx context.Context, canonical, repo string) (GitOID, string) {
	t.Helper()
	oid := resolveExactGitRefForTest(t, canonical, repo, "main")
	path, err := AcquireExactGitWithContext(ctx, canonical, repo, oid)
	if err != nil {
		t.Fatalf("AcquireExactGitWithContext: %v", err)
	}
	return oid, path
}

// spec: exact-snapshot-verification/snapshot-tampered-between-commands-is-rejected-by-the-next-read-only-command
func TestExactGitVerificationScopeDoesNotCrossScopes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := newExactGitRepository(t, "sha1")
	canonical := "https://example.invalid/scope-boundary"
	first := WithExactGitVerificationScope(context.Background())
	oid, path := acquireScopedSnapshot(t, first, canonical, repo)
	if _, err := OpenExactGitReadOnlyWithContext(first, canonical, oid); err != nil {
		t.Fatalf("open in first scope: %v", err)
	}
	if err := os.WriteFile(filepath.Join(path, "resource.txt"), []byte("tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	second := WithExactGitVerificationScope(context.Background())
	if _, err := OpenExactGitReadOnlyWithContext(second, canonical, oid); !errors.Is(err, ErrExactGitSnapshotUntrusted) {
		t.Fatalf("tampered snapshot in a fresh scope error = %v, want ErrExactGitSnapshotUntrusted", err)
	}
}
