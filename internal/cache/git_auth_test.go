package cache

import (
	"context"
	"encoding/pem"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func isolatedGitAuth(t testing.TB) {
	t.Helper()
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		upper := strings.ToUpper(key)
		if strings.HasPrefix(key, "GIT_") || strings.HasPrefix(key, "SSH_") || upper == "HTTP_PROXY" || upper == "HTTPS_PROXY" || upper == "ALL_PROXY" || upper == "NO_PROXY" {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
}

func authFile(t testing.TB, name, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

type gitAuthServer struct {
	repo, url, ca        string
	accepted, challenged atomic.Int64
	server               *httptest.Server
}

func newGitAuthServer(t *testing.T) *gitAuthServer {
	t.Helper()
	f := &gitAuthServer{repo: newExactGitRepository(t, "sha1")}
	gitTest(t, f.repo, "symbolic-ref", "HEAD", "refs/heads/main")
	gitTest(t, f.repo, "update-server-info")
	files := http.FileServer(http.Dir(filepath.Dir(f.repo)))
	f.server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "fixture-user" || password != "synthetic-auth-secret" {
			f.challenged.Add(1)
			w.Header().Set("WWW-Authenticate", `Basic realm="fixture"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.accepted.Add(1)
		files.ServeHTTP(w, r)
	}))
	f.server.Config.ErrorLog = log.New(io.Discard, "", 0)
	f.server.StartTLS()
	t.Cleanup(f.server.Close)
	f.url = f.server.URL + "/" + filepath.Base(f.repo)
	f.ca = authFile(t, "ca.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.server.Certificate().Raw})), 0o600)
	return f
}

// spec: git-authentication/userinfo-urls-with-a-port-use-the-https-diagnostic
func TestGitTransportFailureMessage(t *testing.T) {
	for _, tt := range []struct {
		name, source, message string
	}{
		{"scp", "git@example.invalid:repo", "git.auth-transport-failed: Git SSH connection failed. Verify your SSH agent and repository access"},
		{"ssh", "ssh://git@example.invalid/repo", "git.auth-transport-failed: Git SSH connection failed. Verify your SSH agent and repository access"},
		{"https", "https://example.invalid/repo", "git.auth-transport-failed: transport diagnostics withheld to protect authentication data"},
		{"https userinfo", "https://fixture-user:synthetic-auth-secret@example.invalid:8443/repo", "git.auth-transport-failed: transport diagnostics withheld to protect authentication data"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolatedGitAuth(t)
			realGit, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("AUTH_REAL_GIT", realGit)
			wrapper := authFile(t, "git", "#!/bin/sh\nif [ \"$1\" = config ]; then exec \"$AUTH_REAL_GIT\" \"$@\"; fi\necho synthetic-auth-secret >&2\nexit 128\n", 0o700)
			t.Setenv("PATH", filepath.Dir(wrapper)+string(os.PathListSeparator)+os.Getenv("PATH"))

			err = runGit("", "clone", tt.source, filepath.Join(t.TempDir(), "clone"))
			if err == nil || !strings.Contains(err.Error(), tt.message) {
				t.Fatalf("runGit() error = %q, want message %q", err, tt.message)
			}
			if strings.Contains(err.Error(), "synthetic-auth-secret") {
				t.Fatal("transport diagnostic leaked a secret")
			}
		})
	}
}

func installGitFailureWrapper(t *testing.T, stderr string) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AUTH_REAL_GIT", realGit)
	t.Setenv("FIXTURE_GIT_STDERR", stderr)
	wrapper := authFile(t, "git", `#!/bin/sh
	for arg do
	case "$arg" in
		clone|fetch|ls-remote)
			printf '%s\n' "$FIXTURE_GIT_STDERR" >&2
			exit 128
			;;
	esac
done
exec "$AUTH_REAL_GIT" "$@"
`, 0o700)
	t.Setenv("PATH", filepath.Dir(wrapper)+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// spec: git-authentication/unverified-ssh-host-key-is-explained
// spec: git-authentication/missing-or-private-https-repository-is-explained
// spec: git-authentication/unclassified-transport-failures-keep-the-existing-diagnostic
func TestGitTransportFailureClassification(t *testing.T) {
	const sshHostKey = "git.auth-transport-failed: the SSH host key for github.com is not verified. Verify the host key (for example with ssh -T git@github.com) and add it to ~/.ssh/known_hosts"
	const sshConnectionFailure = "git.auth-transport-failed: Git SSH connection failed. Verify your SSH agent and repository access"
	const repositoryFailure = "git.auth-transport-failed: repository not found or requires credentials. Check the repository URL, or configure a Git credential helper for a private repository"
	tests := []struct {
		name, source, stderr, want string
		forbidden                  []string
	}{
		{
			name:      "unverified SSH host key",
			source:    "ssh://git@github.com:2222/owner/repo.git",
			stderr:    "Host key verification failed.",
			want:      "git.auth-transport-failed: the SSH host key for github.com is not verified. Verify the host key (for example with ssh -T -p 2222 git@github.com) and add it to ~/.ssh/known_hosts",
			forbidden: []string{"ssh://git@github.com:2222", "Host key verification failed."},
		},
		{
			name:      "unverified SSH host key with non-git user",
			source:    "ssh://deploy@host.example/o/r.git",
			stderr:    "Host key verification failed.",
			want:      "git.auth-transport-failed: the SSH host key for host.example is not verified. Verify the host key (for example with ssh -T deploy@host.example) and add it to ~/.ssh/known_hosts",
			forbidden: []string{"ssh://deploy@host.example", "deploy@host.example/o/r.git", "Host key verification failed."},
		},
		{
			name:      "changed SSH host key",
			source:    "git+scp://git@github.com/owner/repo.git",
			stderr:    "REMOTE HOST IDENTIFICATION HAS CHANGED\nHost key verification failed.",
			want:      sshHostKey,
			forbidden: []string{"git+scp://git@github.com/owner/repo.git", "REMOTE HOST IDENTIFICATION HAS CHANGED", "Host key verification failed."},
		},
		{
			name:      "changed SSH host key without verification message",
			source:    "git+scp://git@github.com/owner/repo.git",
			stderr:    "REMOTE HOST IDENTIFICATION HAS CHANGED",
			want:      sshHostKey,
			forbidden: []string{"git+scp://git@github.com/owner/repo.git", "REMOTE HOST IDENTIFICATION HAS CHANGED"},
		},
		{
			name:      "authentication failure with userinfo and port",
			source:    "https://user:tok@host:8443/o/r.git",
			stderr:    "fatal: Authentication failed for 'https://user:tok@host:8443/o/r.git/'",
			want:      repositoryFailure,
			forbidden: []string{"user", "tok", "https://host:8443", "Authentication failed"},
		},
		{
			name:      "HTTPS credential prompt disabled",
			source:    "https://host/o/r.git",
			stderr:    "fatal: could not read Username for 'https://host': terminal prompts disabled",
			want:      repositoryFailure,
			forbidden: []string{"could not read Username", "terminal prompts disabled"},
		},
		{
			name:      "remote reports missing repository",
			source:    "https://host/o/r.git",
			stderr:    "remote: Repository not found.",
			want:      repositoryFailure,
			forbidden: []string{"Repository not found."},
		},
		{
			name:      "fatal missing repository",
			source:    "https://host/o/r.git",
			stderr:    "fatal: repository 'https://host/o/r.git/' not found",
			want:      repositoryFailure,
			forbidden: []string{"fatal: repository 'https://host/o/r.git/' not found"},
		},
		{
			name:      "HTTP status 401",
			source:    "https://host/o/r.git",
			stderr:    "fatal: unable to access: The requested URL returned error: 401",
			want:      repositoryFailure,
			forbidden: []string{"The requested URL returned error: 401"},
		},
		{
			name:      "HTTP status 403",
			source:    "https://host/o/r.git",
			stderr:    "fatal: unable to access: The requested URL returned error: 403",
			want:      repositoryFailure,
			forbidden: []string{"The requested URL returned error: 403"},
		},
		{
			name:      "HTTP status 404",
			source:    "https://host/o/r.git",
			stderr:    "fatal: unable to access: The requested URL returned error: 404",
			want:      repositoryFailure,
			forbidden: []string{"The requested URL returned error: 404"},
		},
		{
			name:      "unclassified SSH failure",
			source:    "ssh://git@host/o/r.git",
			stderr:    "connection reset by peer",
			want:      sshConnectionFailure,
			forbidden: []string{"connection reset by peer"},
		},
		{
			name:      "unclassified HTTPS failure",
			source:    "https://user:tok@host:8443/o/r.git",
			stderr:    "connection reset by peer",
			want:      "git.auth-transport-failed: transport diagnostics withheld to protect authentication data",
			forbidden: []string{"user", "tok", "https://", "connection reset by peer"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolatedGitAuth(t)
			installGitFailureWrapper(t, tt.stderr)
			output, err := execGitContext(context.Background(), "", []string{"clone", "--", tt.source, filepath.Join(t.TempDir(), "clone")})
			if !isGitTransportFailure(err) || err.Error() != tt.want {
				t.Fatalf("execGitContext() error = %v, want %q", err, tt.want)
			}
			if string(output) != tt.want {
				t.Fatalf("execGitContext() output = %q, want diagnostic %q", output, tt.want)
			}
			if strings.Contains(err.Error(), tt.source) || strings.Contains(err.Error(), tt.stderr) {
				t.Fatalf("transport diagnostic exposed the source or stderr: source=%q stderr=%q error=%q", tt.source, tt.stderr, err)
			}
			for _, forbidden := range tt.forbidden {
				if strings.Contains(err.Error(), forbidden) || strings.Contains(string(output), forbidden) {
					t.Fatalf("transport diagnostic exposed %q: output=%q error=%q", forbidden, output, err)
				}
			}
		})
	}
}
