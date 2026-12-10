package cache

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/lockfile"
)

func staticReachability(locks []lockfile.Document, sources ...string) GCReachabilityReader {
	return func(context.Context) (GCReachability, error) {
		return GCReachability{Locks: locks, Sources: sources}, nil
	}
}

func readExactFile(t testing.TB, root, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func exactGitBlobFixture(tb testing.TB, algorithm string, size int) string {
	tb.Helper()
	tb.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	tb.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	root := tb.TempDir()
	gitTest(tb, "", "init", "--object-format="+algorithm, root)
	if err := os.WriteFile(filepath.Join(root, "blob"), []byte(strings.Repeat("x", size)), 0o644); err != nil {
		tb.Fatal(err)
	}
	gitTest(tb, root, "add", "blob")
	gitTest(tb, root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "blob")
	return root
}

func mutableLocalRegistry(t testing.TB) string {
	t.Helper()
	root := t.TempDir()
	work := filepath.Join(root, "work")
	origin := filepath.Join(root, "origin.git")
	for i := 0; i < 16; i++ {
		dir := filepath.Join(work, "skills", fmt.Sprintf("skill-%02d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		content := fmt.Sprintf("---\nname: skill-%02d\ndescription: Local registry fixture\n---\n%s", i, strings.Repeat("Registry instruction.\n", 200))
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"init", "--initial-branch=main", work},
		{"-C", work, "add", "."},
		{"-C", work, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-m", "seed"},
		{"clone", "--bare", work, origin},
	} {
		if output, err := execGit("", args); err != nil {
			t.Fatalf("seed registry: %v: %s", err, output)
		}
	}
	return "file://" + origin
}
