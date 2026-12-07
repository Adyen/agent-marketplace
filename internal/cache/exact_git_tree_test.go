package cache

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadExactGitTrackedTreeLocalMatchesLsTree(t *testing.T) {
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

func TestResolveExactGitRefWithHintContext(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	count := installCountingGit(t)
	repo := newExactGitRepository(t, "sha1")
	canonical := "https://example.invalid/hint-test"

	initialOID := resolveExactGitRefForTest(t, canonical, repo, "main")

	// Unchanged local ref should resolve directly in pure Go with zero git subprocesses.
	beforeFetch := count("fetch")
	beforeLsRemote := count("ls-remote")
	got, err := ResolveExactGitRefWithHintContext(context.Background(), canonical, repo, "main", initialOID)
	if err != nil {
		t.Fatalf("ResolveExactGitRefWithHintContext unchanged: %v", err)
	}
	if got.String() != initialOID.String() {
		t.Fatalf("got %s, want %s", got, initialOID)
	}
	if gotLs := count("ls-remote") - beforeLsRemote; gotLs != 0 {
		t.Fatalf("ls-remote calls on local unchanged ref = %d, want 0", gotLs)
	}
	if gotFetch := count("fetch") - beforeFetch; gotFetch != 0 {
		t.Fatalf("fetch calls on unchanged ref = %d, want 0", gotFetch)
	}

	// Push a new commit: hint mismatches and falls back to fetch.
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
	if err := os.WriteFile(filepath.Join(work, "resource.txt"), []byte("updated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(work, "add", ".")
	run(work, "-c", "commit.gpgsign=false", "commit", "-m", "update")
	run(work, "push", "origin", "HEAD:main")

	beforeFetch = count("fetch")
	updated, err := ResolveExactGitRefWithHintContext(context.Background(), canonical, repo, "main", initialOID)
	if err != nil {
		t.Fatalf("ResolveExactGitRefWithHintContext changed: %v", err)
	}
	if updated.String() == initialOID.String() {
		t.Fatalf("expected updated OID to differ from %s", initialOID)
	}
	if gotFetch := count("fetch") - beforeFetch; gotFetch == 0 {
		t.Fatalf("expected fallback fetch on changed ref")
	}
}

func TestResolveExactGitRefFreshClonePrefersTagLikeGit(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "work")
	bare := filepath.Join(root, "origin.git")
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))

	runGit := func(dir string, args ...string) string {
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
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}

	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(work, "init", "--initial-branch=main")
	if err := os.WriteFile(filepath.Join(work, "f.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(work, "add", ".")
	runGit(work, "-c", "commit.gpgsign=false", "commit", "-m", "v1")
	runGit(work, "tag", "v2")
	tagCommit := runGit(work, "rev-parse", "HEAD")

	// Also create a branch named "v2" pointing to a different commit.
	runGit(work, "checkout", "-b", "v2")
	if err := os.WriteFile(filepath.Join(work, "f.txt"), []byte("branch-v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(work, "add", ".")
	runGit(work, "-c", "commit.gpgsign=false", "commit", "-m", "branch v2")
	branchCommit := runGit(work, "rev-parse", "HEAD")
	if branchCommit == tagCommit {
		t.Fatal("expected distinct branch and tag commits")
	}
	runGit(root, "clone", "--bare", work, bare)

	fetchURL := "file://" + filepath.ToSlash(bare)
	first, err := ResolveExactGitRefWithContext(context.Background(), fetchURL, fetchURL, "v2")
	if err != nil {
		t.Fatalf("first ResolveExactGitRefWithContext: %v", err)
	}
	second, err := ResolveExactGitRefWithContext(context.Background(), fetchURL, fetchURL, "v2")
	if err != nil {
		t.Fatalf("second ResolveExactGitRefWithContext: %v", err)
	}
	if first.String() != second.String() {
		t.Fatalf("fresh clone resolved %s, subsequent fetch resolved %s", first, second)
	}
}
