package cache

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/testutil"
)

func TestReadExactGitTrackedTreeLocalMatchesLsTree(t *testing.T) {
	testutil.IsolateGitEnvironment(t)
	for _, alg := range []string{"sha1", "sha256"} {
		for _, packed := range []bool{false, true} {
			name := alg
			if packed {
				name += "/packed"
			} else {
				name += "/loose"
			}
			t.Run(name, func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				repo := newExactGitRepository(t, alg)
				// Add a nested subdirectory and executable script to exercise subtrees and modes.
				work := t.TempDir()
				run := func(dir string, args ...string) {
					t.Helper()
					cmd := exec.Command("git", args...)
					cmd.Dir = dir
					cmd.Env = append(os.Environ(),
						"GIT_CONFIG_GLOBAL="+os.DevNull,
						"GIT_CONFIG_NOSYSTEM=1",
						"GIT_AUTHOR_NAME=Test",
						"GIT_AUTHOR_EMAIL=test@example.com",
						"GIT_COMMITTER_NAME=Test",
						"GIT_COMMITTER_EMAIL=test@example.com",
					)
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("git %v: %v\n%s", args, err, out)
					}
				}
				run("", "clone", "-b", "main", repo, work)
				subDir := filepath.Join(work, "skills", "alpha", "scripts")
				if err := os.MkdirAll(subDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(work, "skills", "alpha", "SKILL.md"), []byte("# Alpha\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(subDir, "run.sh"), []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
					t.Fatal(err)
				}
				run(work, "add", ".")
				run(work, "-c", "commit.gpgsign=false", "commit", "-m", "add skill")
				run(work, "push", "origin", "HEAD:main")

				canonical := "https://example.invalid/tree-local-" + alg
				oid := resolveExactGitRefForTest(t, canonical, repo, "main")
				snapshot, err := AcquireExactGitWithContext(context.Background(), canonical, repo, oid)
				if err != nil {
					t.Fatalf("AcquireExactGitWithContext: %v", err)
				}
				if packed {
					run(snapshot, "repack", "-ad")
				}

				gitDir := filepath.Join(snapshot, ".git")
				got, ok := readExactGitTrackedTreeLocal(gitDir, oid.Algorithm(), oid.Hex(), ".")
				if alg == "sha256" && packed {
					// Packed sha256 intentionally falls back to git ls-tree.
					if ok {
						t.Fatalf("expected sha256 pack to fall back, got ok=true")
					}
					return
				}
				if !ok {
					t.Fatalf("readExactGitTrackedTreeLocal returned ok=false")
				}
				if err := verifyExactGitTrackedTreeAtRootWithExpected(context.Background(), snapshot, oid.Algorithm(), ".", got); err != nil {
					t.Fatalf("verify with local tree failed: %v", err)
				}

				// Subdirectory root scoping.
				subGot, subOK := readExactGitTrackedTreeLocal(gitDir, oid.Algorithm(), oid.Hex(), "skills/alpha")
				if !subOK {
					t.Fatalf("readExactGitTrackedTreeLocal(skills/alpha) returned ok=false")
				}
				if len(subGot) != 2 {
					t.Fatalf("subGot len = %d, want 2 (%v)", len(subGot), subGot)
				}
				if err := verifyExactGitTrackedTreeAtRootWithExpected(context.Background(), snapshot, oid.Algorithm(), "skills/alpha", subGot); err != nil {
					t.Fatalf("verify with local subtree failed: %v", err)
				}

				// Alternates must force fallback.
				altDir := filepath.Join(gitDir, "objects", "info")
				if err := os.MkdirAll(altDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(altDir, "alternates"), []byte("/nonexistent\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if _, ok := readExactGitTrackedTreeLocal(gitDir, oid.Algorithm(), oid.Hex(), "."); ok {
					t.Fatalf("expected alternates to force fallback")
				}
			})
		}
	}
}

func TestResolveExactGitRefRequiresAdvertisedRef(t *testing.T) {
	testutil.IsolateGitEnvironment(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", filepath.Join(os.Getenv("HOME"), "cache"))
	repo := newExactGitRepository(t, "sha1")
	fetchURL := "file://" + filepath.ToSlash(repo)
	canonical := "https://example.invalid/advertised-ref"
	want := resolveExactGitRefByNamedFetch(t, fetchURL, "main")
	visible, err := ResolveExactGitRefWithContext(context.Background(), canonical, fetchURL, "main")
	if err != nil {
		t.Fatalf("resolve visible ref: %v", err)
	}
	if visible.Hex() != want {
		t.Fatalf("visible ref OID = %s, named fetch got %s", visible.Hex(), want)
	}
	gitTest(t, "", "-C", repo, "config", "uploadpack.hideRefs", "refs/heads/main")
	got, err := ResolveExactGitRefWithContext(context.Background(), canonical, fetchURL, "main")
	if err == nil || got.String() == visible.String() {
		t.Fatalf("resolver returned previously visible pin after the ref was hidden: %s, %v", got, err)
	}
}

func resolveExactGitRefByNamedFetch(t testing.TB, fetchURL, ref string) string {
	t.Helper()
	consumer := t.TempDir()
	gitTest(t, "", "init", "--initial-branch=oracle", consumer)
	gitTest(t, consumer, "fetch", "--force", "--no-tags", "--no-write-fetch-head", "--", fetchURL, ref+":refs/test/oracle")
	return strings.TrimSpace(gitTest(t, consumer, "rev-parse", "refs/test/oracle^{commit}"))
}

func newExactGitRefPrecedenceRepository(t testing.TB, tag, qualifiedRef bool) string {
	t.Helper()
	testutil.IsolateGitEnvironment(t)
	root := t.TempDir()
	work := filepath.Join(root, "work")
	bare := filepath.Join(root, "origin.git")
	gitTest(t, "", "init", "--initial-branch=main", work)
	gitTest(t, work, "config", "user.name", "Test")
	gitTest(t, work, "config", "user.email", "test@example.invalid")
	if err := os.WriteFile(filepath.Join(work, "f.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTest(t, work, "add", ".")
	gitTest(t, work, "commit", "-m", "v1")
	firstCommit := strings.TrimSpace(gitTest(t, work, "rev-parse", "HEAD"))
	if tag {
		gitTest(t, work, "tag", "v2")
	}
	gitTest(t, work, "checkout", "-b", "v2")
	if err := os.WriteFile(filepath.Join(work, "f.txt"), []byte("branch-v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTest(t, work, "add", ".")
	gitTest(t, work, "commit", "-m", "branch v2")
	gitTest(t, "", "clone", "--bare", work, bare)
	if qualifiedRef {
		gitTest(t, "", "-C", bare, "update-ref", "refs/v2", firstCommit)
	}
	return bare
}

func TestResolveExactGitRefFreshClonePrefersTagLikeGit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", filepath.Join(os.Getenv("HOME"), "cache"))
	repo := newExactGitRefPrecedenceRepository(t, true, false)
	fetchURL := "file://" + filepath.ToSlash(repo)
	canonical := "https://example.invalid/tag-branch-precedence"
	want := resolveExactGitRefByNamedFetch(t, fetchURL, "v2")
	first, err := ResolveExactGitRefWithContext(context.Background(), canonical, fetchURL, "v2")
	if err != nil {
		t.Fatalf("cold ResolveExactGitRefWithContext: %v", err)
	}
	second, err := ResolveExactGitRefWithContext(context.Background(), canonical, fetchURL, "v2")
	if err != nil {
		t.Fatalf("warm ResolveExactGitRefWithContext: %v", err)
	}
	if first.Hex() != want || second.Hex() != want {
		t.Fatalf("named fetch OID = %s; cold resolver = %s, warm resolver = %s", want, first.Hex(), second.Hex())
	}
}

func TestResolveExactGitRefFreshCloneHonorsRefsNamespace(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", filepath.Join(os.Getenv("HOME"), "cache"))
	repo := newExactGitRefPrecedenceRepository(t, false, true)
	fetchURL := "file://" + filepath.ToSlash(repo)
	canonical := "https://example.invalid/ref-namespace-precedence"
	want := resolveExactGitRefByNamedFetch(t, fetchURL, "v2")
	cold, coldErr := ResolveExactGitRefWithContext(context.Background(), canonical, fetchURL, "v2")
	warm, warmErr := ResolveExactGitRefWithContext(context.Background(), canonical, fetchURL, "v2")
	if coldErr != nil || warmErr != nil {
		t.Fatalf("resolve shorthand competing refs: cold=%v warm=%v", coldErr, warmErr)
	}
	if cold.Hex() != want || warm.Hex() != want {
		t.Fatalf("named fetch OID = %s; cold resolver = %s, warm resolver = %s", want, cold.Hex(), warm.Hex())
	}
}
