package acquire

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// spec: marketplace-source-observation/a-branch-resolves-to-its-tip-commit
func TestResolveRemoteRefReturnsAdvancedBranchTip(t *testing.T) {
	isolateGitConfig(t)
	repo := createGitRepo(t, map[string]string{"README.md": "first"})
	bare := bareGitFixture(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("second"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, repo, "second")
	want := gitTestOutput(t, repo, "rev-parse", "HEAD")
	runBareGitTestCommand(t, bare, "fetch", "--quiet", repo, "+refs/heads/main:refs/heads/main")

	got, err := ResolveRemoteRef(context.Background(), "file://"+bare, "main", Credentials{}, time.Minute)
	if err != nil {
		t.Fatalf("ResolveRemoteRef: %v", err)
	}
	if got != want {
		t.Fatalf("resolved commit = %q, want advanced branch tip %q", got, want)
	}
}

// spec: marketplace-source-observation/an-annotated-tag-resolves-to-the-peeled-commit
func TestResolveRemoteRefResolvesAnnotatedAndLightweightTags(t *testing.T) {
	isolateGitConfig(t)
	repo := createGitRepo(t, map[string]string{"README.md": "tag target"})
	want := gitTestOutput(t, repo, "rev-parse", "HEAD")
	runGitTestCommand(t, repo, "git", "tag", "-a", "annotated", "-m", "annotated release", "HEAD")
	runGitTestCommand(t, repo, "git", "tag", "lightweight", "HEAD")
	bare := bareGitFixture(t, repo)

	for _, ref := range []string{"annotated", "lightweight"} {
		t.Run(ref, func(t *testing.T) {
			got, err := ResolveRemoteRef(context.Background(), "file://"+bare, ref, Credentials{}, time.Minute)
			if err != nil {
				t.Fatalf("ResolveRemoteRef(%q): %v", ref, err)
			}
			if got != want {
				t.Fatalf("resolved commit = %q, want tag target %q", got, want)
			}
		})
	}
}

// spec: marketplace-source-observation/a-full-commit-resolves-without-contacting-the-origin
func TestResolveRemoteRefReturnsFullCommitWithoutGitProcess(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	for _, length := range []int{40, 64} {
		commit := strings.Repeat("a", length)
		got, err := ResolveRemoteRef(context.Background(), "http://127.0.0.1:1/unreachable.git", commit, Credentials{}, time.Second)
		if err != nil {
			t.Fatalf("ResolveRemoteRef(%d-char full commit): %v", length, err)
		}
		if got != commit {
			t.Fatalf("resolved commit = %q, want %q", got, commit)
		}
	}
}

// spec: marketplace-source-observation/a-short-ref-naming-both-a-branch-and-a-tag-resolves-to-the-tag
func TestResolveRemoteRefPrefersTagForAmbiguousShortRef(t *testing.T) {
	isolateGitConfig(t)
	repo := createGitRepo(t, map[string]string{"README.md": "tag target"})
	runGitTestCommand(t, repo, "git", "tag", "-a", "dup", "-m", "tag release", "HEAD")
	tagTarget := gitTestOutput(t, repo, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("branch tip"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, repo, "branch tip")
	runGitTestCommand(t, repo, "git", "branch", "dup", "HEAD")
	branchTip := gitTestOutput(t, repo, "rev-parse", "HEAD")
	bare := bareGitFixture(t, repo)
	origin := "file://" + bare

	for _, ref := range []string{"dup", "origin/dup", "refs/remotes/origin/dup"} {
		t.Run(ref, func(t *testing.T) {
			got, err := ResolveRemoteRef(context.Background(), origin, ref, Credentials{}, time.Minute)
			if err != nil {
				t.Fatalf("ResolveRemoteRef(%q): %v", ref, err)
			}
			if got != tagTarget || got == branchTip {
				t.Fatalf("resolved commit = %q, want annotated tag peeled commit %q (branch tip %q)", got, tagTarget, branchTip)
			}
			assertAcquiredCommit(t, origin, ref, got)
		})
	}
}

func assertAcquiredCommit(t *testing.T, origin, ref, resolved string) {
	t.Helper()
	acquired, err := Clone(context.Background(), origin, ref, Credentials{}, Limits{}, time.Minute)
	if err != nil {
		t.Fatalf("Clone(%q): %v", ref, err)
	}
	defer func() { _ = acquired.Release() }()
	if acquired.Commit != resolved {
		t.Fatalf("acquisition of %q commit = %q, want resolved commit %q", ref, acquired.Commit, resolved)
	}
}

// spec: marketplace-source-observation/ref-resolution-errors-and-logs-never-contain-credentials
func TestResolveRemoteRefRedactsCredentialErrorsAndLogs(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	const token = "probe-token-secret"
	const password = "url-password-secret"
	origin := "http://probe-user:" + password + "@" + address + "/unreachable.git"
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(previous)

	_, err = ResolveRemoteRef(context.Background(), origin, "main", Credentials{Token: token}, time.Second)
	if err == nil {
		t.Fatal("ResolveRemoteRef unexpectedly succeeded against an unreachable origin")
	}
	if !strings.Contains(err.Error(), "ls-remote --") || !strings.Contains(err.Error(), "***@") {
		t.Fatalf("error did not prove redacted Git failure: %v", err)
	}
	for _, secret := range []string{token, password} {
		if strings.Contains(err.Error(), secret) || strings.Contains(logs.String(), secret) {
			t.Fatalf("credential %q leaked in error or log: error=%v logs=%q", secret, err, logs.String())
		}
	}
}

func isolateGitConfig(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func bareGitFixture(t *testing.T, repo string) string {
	t.Helper()
	bare := filepath.Join(t.TempDir(), "origin.git")
	cmd := exec.Command("git", "clone", "--bare", "--quiet", repo, bare)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("clone bare fixture: %v\n%s", err, output)
	}
	return bare
}

func gitTestOutput(t *testing.T, repo string, args ...string) string {
	t.Helper()
	cmdArgs := append([]string{"-C", repo}, args...)
	cmd := exec.Command("git", cmdArgs...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func runBareGitTestCommand(t *testing.T, bare string, args ...string) {
	t.Helper()
	cmdArgs := append([]string{"--git-dir", bare}, args...)
	cmd := exec.Command("git", cmdArgs...)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}
