package cache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Adyen/agent-marketplace/internal/giturl"
	"github.com/Adyen/agent-marketplace/internal/processstart"
	"github.com/Adyen/agent-marketplace/internal/redact"
)

const maxGitOutputBytes = 64 * 1024

// boundedGitOutput keeps only the first 64 KiB of a subprocess stream. buf is
// unexported so os/exec's io.Copy cannot reach bytes.Buffer.ReadFrom and bypass
// the cap.
type boundedGitOutput struct {
	buf bytes.Buffer
}

func (b *boundedGitOutput) Write(p []byte) (int, error) {
	n := len(p)
	if remaining := maxGitOutputBytes - b.buf.Len(); remaining > 0 {
		if len(p) > remaining {
			p = p[:remaining]
		}
		_, _ = b.buf.Write(p)
	}
	return n, nil
}

func (b *boundedGitOutput) String() string {
	return b.buf.String()
}

// redactSecrets removes embedded credentials from any URLs found in s while
// preserving the rest for debugging. Strings without credentials are returned
// unchanged, so it is safe to apply to arbitrary log fields (URLs, git stderr).
func redactSecrets(s string) string {
	return redact.URL(s)
}

// redactArgs applies redactSecrets to each git argument (the clone argument
// list carries the registry URL, which may embed credentials).
func redactArgs(args []string) []string {
	return redact.Strings(args)
}

func CloneOrPull(url, ref string) (string, error) {
	return withRegistryLocks(context.Background(), []string{url}, lockfileExclusive, func() (string, error) {
		return cloneOrPull(url, ref)
	})
}

func cloneOrPull(url, ref string) (string, error) {
	if err := validateGitURL(url); err != nil {
		return "", fmt.Errorf("validate registry url: %w", err)
	}
	if err := validateGitRef(ref); err != nil {
		return "", fmt.Errorf("validate registry ref: %w", err)
	}

	cachePath := RegistryCachePath(url, ref)
	cacheExists, err := validateRegistryCachePath(cachePath)
	if err != nil {
		return "", fmt.Errorf("check cache path %q: %w", cachePath, err)
	}
	if err := validateRegistryRefCheckout(url, ref, cachePath, cacheExists); err != nil {
		return "", err
	}

	redactedURL := redactSecrets(url)

	if !cacheExists {
		slog.Debug("registry cache miss; cloning", "url", redactedURL, "ref", ref, "cache_path", cachePath)
		if _, err := validateRegistryCachePath(filepath.Dir(cachePath)); err != nil {
			return "", fmt.Errorf("validate cache parent for %q: %w", cachePath, err)
		}
		if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
			return "", fmt.Errorf("create cache parent for %q: %w", cachePath, err)
		}
		if _, err := validateRegistryCachePath(cachePath); err != nil {
			return "", fmt.Errorf("validate cache path before clone %q: %w", cachePath, err)
		}

		if err := runGit("", "clone", url, cachePath); err != nil {
			return "", fmt.Errorf("clone registry %q into %q: %w", redactedURL, cachePath, err)
		}
		cacheExists, err = validateRegistryCachePath(cachePath)
		if err != nil {
			return "", fmt.Errorf("validate cloned cache path %q: %w", cachePath, err)
		}
		if !cacheExists {
			return "", fmt.Errorf("clone registry %q did not create cache path %q", redactedURL, cachePath)
		}
	} else {
		slog.Debug("registry cache hit; fetching", "url", redactedURL, "ref", ref, "cache_path", cachePath)
		if _, err := validateRegistryCachePath(cachePath); err != nil {
			return "", fmt.Errorf("validate cache path before fetch %q: %w", cachePath, err)
		}
		if err := sanitizeLegacyGitOrigin(cachePath, url); err != nil {
			return "", fmt.Errorf("sanitize cached registry origin: %w", err)
		}
		if err := runGit(cachePath, "fetch", url); err != nil {
			slog.Warn("using stale cache after fetch failed", "url", redactedURL, "ref", ref, "error", err)
			if _, validateErr := validateRegistryCachePath(cachePath); validateErr != nil {
				return "", fmt.Errorf("validate stale cache at %q: %w", cachePath, validateErr)
			}
			if checkoutErr := checkoutResolvedRef(cachePath, ref); checkoutErr != nil {
				return "", fmt.Errorf("use stale cache at %q: %w", cachePath, checkoutErr)
			}
			return cachePath, nil
		}
	}

	if _, err := validateRegistryCachePath(cachePath); err != nil {
		return "", fmt.Errorf("validate cache path before checkout %q: %w", cachePath, err)
	}
	slog.Debug("checking out registry ref", "url", redactedURL, "ref", ref, "cache_path", cachePath)
	if err := checkoutResolvedRef(cachePath, ref); err != nil {
		return "", fmt.Errorf("checkout %q in %q: %w", ref, cachePath, err)
	}

	return cachePath, nil
}

// DefaultBranch returns the branch advertised by a remote repository's HEAD.
func DefaultBranch(ctx context.Context, url string) (string, error) {
	branch, _, err := RemoteDefaultBranch(ctx, url)
	return branch, err
}

// RemoteDefaultBranch returns the branch and commit advertised by a remote
// repository's HEAD in one ls-remote request.
func RemoteDefaultBranch(ctx context.Context, url string) (branch, commit string, err error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return "", "", errors.New("registry url is required")
	}
	output, err := runGitOutputContext(ctx, "", "ls-remote", "--symref", url, "HEAD")
	if err != nil {
		return "", "", fmt.Errorf("determine default branch for registry %q: %w", redactSecrets(url), err)
	}
	return advertisedDefaultBranch(output)
}

// ProbeDefaultBranch is DefaultBranch with every Git credential helper
// disabled, including helpers from the current directory's repository
// configuration. A transport reachability probe uses it so that a helper
// cannot make a repository look anonymously reachable.
func ProbeDefaultBranch(ctx context.Context, url string) (branch, commit string, err error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return "", "", errors.New("registry url is required")
	}
	if err := validateGitURL(url); err != nil {
		return "", "", err
	}
	output, err := runGitRawOutputContext(ctx, "", []string{"-c", "credential.helper=", "ls-remote", "--symref", "--", url, "HEAD"}, time.Now())
	if err != nil {
		return "", "", fmt.Errorf("probe default branch for registry %q: %w", redactSecrets(url), err)
	}
	return advertisedDefaultBranch(output)
}

// advertisedDefaultBranch parses `git ls-remote --symref <url> HEAD` output.
func advertisedDefaultBranch(output string) (branch, commit string, err error) {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		switch {
		case len(fields) == 3 && fields[0] == "ref:" && fields[2] == "HEAD":
			const prefix = "refs/heads/"
			if strings.HasPrefix(fields[1], prefix) && len(fields[1]) > len(prefix) {
				branch = strings.TrimPrefix(fields[1], prefix)
			}
		case len(fields) == 2 && fields[1] == "HEAD":
			commit = fields[0]
		}
	}

	if branch == "" {
		return "", "", fmt.Errorf("remote did not advertise a default branch")
	}
	if !giturl.IsFullObjectID(commit) {
		return "", "", fmt.Errorf("remote did not advertise a commit for default branch %q", branch)
	}
	return branch, commit, nil
}

// CheckoutAt reports whether the cached checkout of url at ref is already at
// commit, without touching the network.
func CheckoutAt(ctx context.Context, url, ref, commit string) bool {
	cachePath := RegistryCachePath(url, ref)
	current, err := WithRegistryReadLockWithContext(ctx, []string{url}, func() (bool, error) {
		cacheExists, err := validateRegistryCachePath(cachePath)
		if err != nil || !cacheExists {
			return false, err
		}
		if err := validateRegistryRefCheckout(url, ref, cachePath, true); err != nil {
			return false, err
		}
		resolved, err := resolveRemoteRef(cachePath, ref)
		if err != nil {
			return false, err
		}
		head, err := runGitOutput(cachePath, "rev-parse", "HEAD")
		if err != nil {
			return false, err
		}
		return resolved == commit && strings.TrimSpace(head) == commit, nil
	})
	return err == nil && current
}

func checkoutResolvedRef(repoDir, ref string) error {
	slog.Debug("checking out resolved registry ref", "repo_dir", repoDir, "ref", ref)
	return runGit(repoDir, "checkout", ref)
}

// validateRegistryCachePath rejects symlinked cache roots, ancestors, and
// existing paths before git or directory operations use them. The checks are
// intentionally best-effort process-local guards, not cross-process or
// openat-style atomic guarantees.
func validateRegistryCachePath(path string) (bool, error) {
	cacheRoot := CacheDir()
	cacheBoundary := cacheRoot
	if homeDir, err := os.UserHomeDir(); err == nil && homeDir != "" {
		// Validate through HOME so a symlinked HOME/.cache ancestor cannot
		// redirect registry acquisition into an external tree.
		cacheBoundary = homeDir
	}
	if err := ValidateDirectoryAncestry(cacheBoundary, cacheRoot); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("validate cache root %q: %w", cacheRoot, err)
	}
	if err := ValidateDirectoryAncestry(cacheRoot, path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}

	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("cache path %q is a symlink", path)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("cache path %q is not a directory", path)
	}
	return true, nil
}

// validateRegistryRefCheckout keeps each ref's mutable cache directory its own
// Git checkout. A slash-containing ref maps to nested directories, so without
// this check Git would discover and mutate an enclosing repository: another
// ref's checkout, or any repository above the cache such as a HOME dotfiles
// checkout.
func validateRegistryRefCheckout(url, ref, cachePath string, cacheExists bool) error {
	registryDir := filepath.Join(CacheDir(), HashURL(url))
	for dir := filepath.Dir(cachePath); dir != registryDir && strings.HasPrefix(dir, registryDir+string(filepath.Separator)); dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return fmt.Errorf("registry ref %q cannot be cached at %q: it lies inside the cached checkout of another ref at %q", ref, cachePath, dir)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("check cache ancestor %q for ref %q: %w", dir, ref, err)
		}
	}
	if !cacheExists {
		return nil
	}
	info, err := os.Lstat(filepath.Join(cachePath, ".git"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("check cache checkout %q for ref %q: %w", cachePath, ref, err)
	}
	if err != nil || !info.IsDir() {
		return fmt.Errorf("registry ref %q cannot be cached at %q: the directory exists but is not its own Git checkout", ref, cachePath)
	}
	return nil
}

func runGit(repoDir string, args ...string) error {
	_, err := runGitOutput(repoDir, args...)
	return err
}

func runGitOutput(repoDir string, args ...string) (string, error) {
	return runGitOutputContext(context.Background(), repoDir, args...)
}

func runGitOutputContext(ctx context.Context, repoDir string, args ...string) (string, error) {
	if len(args) == 0 {
		return "", errors.New("runGit: no git command")
	}

	start := time.Now()
	safeArgs, err := prepareGitArgs(repoDir, args)
	if err != nil {
		return "", err
	}
	return runGitRawOutputContext(ctx, repoDir, safeArgs, start)
}

func prepareGitArgs(repoDir string, args []string) ([]string, error) {
	op := args[0]

	var safeArgs []string
	switch op {
	case "clone":
		if len(args) != 3 {
			return nil, fmt.Errorf("runGit: clone requires url and dir, got %d args", len(args))
		}
		url, dir := args[1], args[2]
		if err := validateGitURL(url); err != nil {
			return nil, err
		}
		safeArgs = []string{"clone", "--", url, dir}
	case "fetch":
		if len(args) != 1 && len(args) != 2 {
			return nil, fmt.Errorf("runGit: fetch requires zero or one source, got %d args", len(args)-1)
		}
		safeArgs = []string{"fetch", "--tags", "--prune", "--no-write-fetch-head", "--", "origin"}
		if len(args) == 2 {
			if err := validateGitURL(args[1]); err != nil {
				return nil, err
			}
			safeArgs = []string{"fetch", "--tags", "--prune", "--no-write-fetch-head", "--", args[1], "+refs/heads/*:refs/remotes/origin/*"}
		}
	case "checkout":
		var ref string
		switch {
		case len(args) == 2:
			ref = args[1]
		case len(args) == 3 && args[1] == "--force":
			ref = args[2]
		default:
			// Unknown checkout invocation; pass through raw (used by benchmarks).
			return args, nil
		}
		if err := validateGitRef(ref); err != nil {
			return nil, err
		}
		commit, err := resolveRemoteRef(repoDir, ref)
		if err != nil {
			return nil, err
		}
		if err := validateGitRef(commit); err != nil {
			return nil, err
		}
		safeArgs = []string{"checkout", "--force", commit}
	case "ls-remote":
		if len(args) != 4 || args[1] != "--symref" || args[3] != "HEAD" {
			return nil, fmt.Errorf("runGit: unsupported ls-remote arguments")
		}
		if err := validateGitURL(args[2]); err != nil {
			return nil, err
		}
		safeArgs = []string{"ls-remote", "--symref", "--", args[2], "HEAD"}
	default:
		// Other git subcommands used by benchmark setup; still run without a shell
		// and with the hardened git environment.
		return args, nil
	}

	return safeArgs, nil
}

func runGitRawOutputContext(ctx context.Context, repoDir string, safeArgs []string, start time.Time) (string, error) {
	redactedSafe := redactArgs(safeArgs)
	slog.Debug("git command start", "dir", repoDir, "args", redactedSafe)

	output, err := execGitContext(ctx, repoDir, safeArgs)

	if err == nil {
		slog.Debug("git command end", "dir", repoDir, "args", redactedSafe, "duration_ms", time.Since(start).Milliseconds(), "success", true)
		return string(output), nil
	}

	trimmedOutput := redactSecrets(strings.TrimSpace(string(output)))
	slog.Debug("git command end", "dir", repoDir, "args", redactedSafe, "duration_ms", time.Since(start).Milliseconds(), "success", false, "stderr", trimmedOutput)
	if isGitTransportFailure(err) {
		return "", err
	}
	args := stripGitConfigArgs(safeArgs)
	if len(args) == 5 && args[0] == "ls-remote" && args[1] == "--symref" && args[2] == "--" && args[4] == "HEAD" {
		if canonical, cerr := canonicalGitTransport(args[3]); cerr == nil {
			if diagnostic, ok := classifiedGitTransportFailure(canonical, string(output)); ok {
				return "", &gitTransportFailure{message: diagnostic, cause: err}
			}
		}
	}

	redactedCmd := strings.Join(redactedSafe, " ")
	if trimmedOutput == "" {
		return "", fmt.Errorf("git %s: %w", redactedCmd, err)
	}

	// Bound the error message to prevent screen flooding. Git can emit
	// multi-page stacktraces and verbose diagnostics; keep only the first
	// line for the user-facing error, preserving full detail in the log.
	firstLine := trimmedOutput
	if idx := strings.IndexByte(firstLine, '\n'); idx >= 0 {
		firstLine = firstLine[:idx]
	}
	firstLine = truncateGitError(firstLine)
	return "", fmt.Errorf("git %s: %w: %s", redactedCmd, err, firstLine)
}

// execGit runs git in repoDir with the minimal allowlisted environment and
// hardened protocol allowlist.
func execGit(repoDir string, args []string) ([]byte, error) {
	return execGitContext(context.Background(), repoDir, args)
}

// execGitContext runs git with cancellation while retaining the protocol and
// environment hardening shared by registry and exact-snapshot operations.
func execGitContext(ctx context.Context, repoDir string, args []string) ([]byte, error) {
	hardened := []string{
		"-c", "protocol.ext.allow=never",
		"-c", "protocol.remote.allow=never",
		"-c", "protocol.file.allow=always",
	}
	cmd := processstart.Detached(ctx, "git", append(hardened, args...)...)
	if repoDir != "" {
		cmd.Dir = repoDir
	}
	cmd.Env = gitEnv()
	operands := stripGitConfigArgs(args)
	advertisement := len(operands) >= 5 && operands[0] == "ls-remote" && operands[1] == "--refs" && operands[2] == "--"
	source, acquisition := gitAcquisition(args)
	if advertisement {
		source = operands[3]
	}
	if acquisition || advertisement {
		var err error
		var resolvedSource string
		cmd.Env, resolvedSource, err = gitAuthEnvironment(ctx, repoDir, cmd.Env, source)
		if err != nil {
			return nil, err
		}
		var publicSource string
		cmd.Env, publicSource, err = gitCredentialEnvironment(cmd.Env, source)
		if err != nil {
			return nil, err
		}
		if publicSource != source {
			for i, arg := range cmd.Args {
				if arg == source {
					cmd.Args[i] = publicSource
					break
				}
			}
		}
		var stderr, stdout boundedGitOutput
		cmd.Stderr = &stderr
		if advertisement {
			cmd.Stdout = &stdout
		}
		if err := cmd.Run(); err != nil {
			diagnostic := gitTransportFailureDiagnostic(resolvedSource, stderr.String())
			return []byte(diagnostic), &gitTransportFailure{message: diagnostic, cause: err}
		}
		if advertisement && stdout.buf.Len() < maxGitOutputBytes {
			return stdout.buf.Bytes(), nil
		}
		return nil, nil
	}
	return cmd.CombinedOutput()
}

// resolveRemoteRef resolves a validated ref to a commit hash in the repository.
// It tries the remote tracking branch first, then tags, then a raw ref.
func resolveRemoteRef(repoDir, ref string) (string, error) {
	if err := validateGitRef(ref); err != nil {
		return "", err
	}

	candidates := []string{
		fmt.Sprintf("origin/%s", ref),
		fmt.Sprintf("refs/tags/%s^{commit}", ref),
		fmt.Sprintf("%s^{commit}", ref),
	}

	var lastErr error
	var lastOutput []byte
	for _, candidate := range candidates {
		slog.Debug("resolving remote ref", "repo_dir", repoDir, "candidate", candidate)
		output, err := execGit(repoDir, []string{"rev-parse", "--verify", candidate})
		if err == nil {
			return strings.TrimSpace(string(output)), nil
		}
		lastErr = err
		lastOutput = output
	}

	trimmed := redactSecrets(strings.TrimSpace(string(lastOutput)))
	if trimmed == "" {
		return "", fmt.Errorf("resolve ref %q: %w", ref, lastErr)
	}
	firstLine := trimmed
	if idx := strings.IndexByte(firstLine, '\n'); idx >= 0 {
		firstLine = firstLine[:idx]
	}
	firstLine = truncateGitError(firstLine)
	return "", fmt.Errorf("resolve ref %q: %w: %s", ref, lastErr, firstLine)
}

// gitEnv returns a minimal allowlisted environment for git subprocesses.
// It drops all GIT_* variables except an explicit allowlist, then sets the
// safe overrides required by the Git acquisition hardening policy.
func gitEnv() []string {
	allowedGIT := map[string]bool{
		"GIT_SSH":         true,
		"GIT_SSH_COMMAND": true,
		"GIT_SSL_CERT":    true,
		"GIT_SSL_KEY":     true,
		"GIT_SSL_CAINFO":  true,
		"GIT_SSL_CAPATH":  true,
		"GIT_ASKPASS":     true,
		"GIT_HTTP_PROXY":  true,
		"GIT_HTTPS_PROXY": true,
		"GIT_NO_PROXY":    true,
	}

	var env []string
	for _, e := range os.Environ() {
		key, _, _ := strings.Cut(e, "=")
		if strings.HasPrefix(key, "GIT_") && !allowedGIT[key] {
			continue
		}
		env = append(env, e)
	}

	if os.Getenv("GIT_ASKPASS") == "" {
		env = append(env, "GIT_ASKPASS=echo")
	}
	env = append(env,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"SSH_ASKPASS_REQUIRE=never",
	)
	return env
}

// validateGitURL rejects option-like URLs, NUL/vertical-tab characters, and
// unsupported or dangerous transport protocols while allowing the protocols
// used by the project (ssh, https, http, file) and local filesystem paths.
func validateGitURL(raw string) error { return giturl.ValidateURL(raw) }

// validateGitRef delegates to the canonical Git safety policy shared with
// configuration parsing and other acquisition paths.
func validateGitRef(raw string) error { return giturl.ValidateRef(raw) }

const maxGitErrorChars = 200

func truncateGitError(message string) string {
	runes := []rune(message)
	if len(runes) <= maxGitErrorChars {
		return message
	}
	return string(runes[:maxGitErrorChars-1]) + "…"
}

// ValidateGitURL wraps validateGitURL for reuse by Marketplace acquisition.
func ValidateGitURL(raw string) error { return validateGitURL(raw) }

// ValidateGitRef wraps validateGitRef for reuse by Marketplace acquisition.
func ValidateGitRef(raw string) error { return validateGitRef(raw) }

// ResolveRemoteRef wraps resolveRemoteRef for reuse by Marketplace acquisition.
func ResolveRemoteRef(repoDir, ref string) (string, error) { return resolveRemoteRef(repoDir, ref) }

// GitEnv returns the hardened environment used for git subprocesses.
func GitEnv() []string { return gitEnv() }
