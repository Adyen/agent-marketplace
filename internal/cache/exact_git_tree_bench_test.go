package cache

import (
	"context"
	"path/filepath"
	"testing"
)

func BenchmarkVerifyExactGitTrackedTree(b *testing.B) {
	b.Setenv("HOME", b.TempDir())
	repo := newExactGitRepository(b, "sha1")
	canonical := "https://example.invalid/bench-tree"
	oid := resolveExactGitRefForTest(b, canonical, repo, "main")
	snapshot, err := AcquireExactGitWithContext(context.Background(), canonical, repo, oid)
	if err != nil {
		b.Fatal(err)
	}
	gitDir := filepath.Join(snapshot, ".git")

	b.Run("local-reader", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			expected, ok := readExactGitTrackedTreeLocal(gitDir, oid.Algorithm(), oid.Hex(), ".")
			if !ok {
				b.Fatal("local reader unexpectedly fell back")
			}
			if err := verifyExactGitTrackedTreeAtRootWithExpected(context.Background(), snapshot, oid.Algorithm(), ".", expected); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("git-ls-tree-fallback", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := verifyExactGitTrackedTreeAtRootWithContext(context.Background(), snapshot, oid.Algorithm(), "."); err != nil {
				b.Fatal(err)
			}
		}
	})
}
