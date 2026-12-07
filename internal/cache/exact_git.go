package cache

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/processstart"
	"golang.org/x/sys/unix"
)

var (
	ErrExactGitSnapshotUnavailable     = errors.New("exact git snapshot unavailable")
	ErrExactGitSnapshotUntrusted       = errors.New("exact git snapshot untrusted")
	ErrExactGitCoordinationUnavailable = errors.New("exact git coordination infrastructure unavailable")
	ErrGitOIDMismatch                  = errors.New("git oid mismatch")
	errGitBlobSizeMismatch             = errors.New("git blob size mismatch")
)

type GitOID = lockfile.GitOID

func ParseGitOID(value string) (GitOID, error) {
	return lockfile.ParseGitOID(value)
}

func validateGitOID(oid GitOID) error {
	_, err := lockfile.ParseGitOID(oid.String())
	return err
}

const exactGitLockTimeout = 30 * time.Second

type exactGitNamespaceLeaseContextKey struct{}

// ContextWithExactGitNamespaceLease marks downstream exact-cache consumers as
// covered by a namespace lease already held by the caller. Callers must not use
// the returned context after releasing that lease.
func ContextWithExactGitNamespaceLease(ctx context.Context) context.Context {
	return context.WithValue(ctx, exactGitNamespaceLeaseContextKey{}, true)
}

func exactGitNamespaceLeaseHeld(ctx context.Context) bool {
	return ctx != nil && ctx.Value(exactGitNamespaceLeaseContextKey{}) == true
}

type exactGitNamespaceExclusiveContextKey struct{}

func exactGitNamespaceExclusiveHeld(ctx context.Context) bool {
	return ctx != nil && ctx.Value(exactGitNamespaceExclusiveContextKey{}) == true
}

func ResolveExactGitRef(canonicalSource, fetchURL, ref string) (GitOID, error) {
	ctx, cancel := context.WithTimeout(context.Background(), exactGitLockTimeout)
	defer cancel()
	return ResolveExactGitRefWithContext(ctx, canonicalSource, fetchURL, ref)
}

func ResolveExactGitRefWithContext(ctx context.Context, canonicalSource, fetchURL, ref string) (GitOID, error) {
	if err := ctx.Err(); err != nil {
		return GitOID{}, err
	}
	if err := validateExactGitInputs(canonicalSource, fetchURL); err != nil {
		return GitOID{}, err
	}
	if err := validateGitRef(ref); err != nil {
		return GitOID{}, fmt.Errorf("validate git ref: %w", err)
	}

	var oid GitOID
	err := withExactGitLock(ctx, sourceKey(canonicalSource), func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		store := exactGitObjectStorePath(canonicalSource)
		exists, err := validateExactGitDirectory(store)
		if err != nil {
			return fmt.Errorf("validate git object store: %w", err)
		}
		justCloned := false
		if !exists {
			if err := cloneExactGitObjectStoreWithContext(ctx, fetchURL, store); err != nil {
				return err
			}
			justCloned = true
		}
		if err := sanitizeExactGitConfigWithContext(ctx, store); err != nil {
			return fmt.Errorf("sanitize git object store config: %w", err)
		}
		var format string
		if state, ok := readExactGitLocalState(store, true); ok {
			format = state.objectFormat
		} else {
			format, err = exactGitOutputWithContext(ctx, store, "rev-parse", "--show-object-format")
			if err != nil {
				return fmt.Errorf("query git object format: %w", err)
			}
		}
		// A fresh --mirror clone already fetched every remote ref; skip a
		// redundant immediate second fetch when ref resolves unambiguously as
		// a branch (and no same-named tag exists, since git prefers tags).
		if justCloned && !strings.HasPrefix(ref, "refs/") {
			_, hasTag := resolveLocalGitDirRefCommit(store, "refs/tags/"+ref)
			if !hasTag {
				if _, revErr := exactGitOutputWithContext(ctx, store, "rev-parse", "--verify", "refs/tags/"+ref); revErr == nil {
					hasTag = true
				}
			}
			if !hasTag {
				if localHex, ok := resolveLocalGitDirRefCommit(store, "refs/heads/"+ref); ok {
					oid, err = ParseGitOID(format + ":" + localHex)
					return err
				}
				if raw, revErr := exactGitOutputWithContext(ctx, store, "rev-parse", "--verify", "refs/heads/"+ref+"^{commit}"); revErr == nil && raw != "" {
					oid, err = ParseGitOID(format + ":" + raw)
					return err
				}
			}
		}
		const resolvedRef = "refs/agent-marketplace/resolved"
		if err := runExactGitWithContext(ctx, store, "fetch", "--force", "--no-tags", "--no-write-fetch-head", "--", fetchURL, ref+":"+resolvedRef); err != nil {
			if isGitTransportFailure(err) {
				return err
			}
			return fmt.Errorf("fetch mutable ref %q: %w", ref, err)
		}
		defer func() { removeExactGitLooseRef(store, resolvedRef) }()
		raw, err := exactGitOutputWithContext(ctx, store, "rev-parse", "--verify", resolvedRef+"^{commit}")
		if err != nil {
			return fmt.Errorf("resolve fetched ref %q: %w", ref, err)
		}
		oid, err = ParseGitOID(format + ":" + raw)
		return err
	})
	if err != nil {
		return GitOID{}, err
	}
	slog.Debug("resolved exact git ref", "source", redactSecrets(canonicalSource), "ref", ref, "algorithm", oid.Algorithm())
	return oid, nil
}

// ResolveExactGitRefWithHintContext resolves ref against fetchURL, using a
// lightweight ls-remote check when hintOID is already known so unchanged refs
// avoid fetching objects or acquiring the object-store lock. Any mismatch,
// ambiguity, or error falls back to ResolveExactGitRefWithContext.
// ResolveExactGitRefWithHintContext resolves ref against fetchURL, checking
// local file:// repositories directly and using a lightweight ls-remote check
// for remote repositories when hintOID is already known so unchanged refs avoid
// fetching objects or acquiring the object-store lock. Any mismatch, ambiguity,
// or error falls back to ResolveExactGitRefWithContext.
func ResolveExactGitRefWithHintContext(ctx context.Context, canonicalSource, fetchURL, ref string, hintOID GitOID) (GitOID, error) {
	if err := ctx.Err(); err != nil {
		return GitOID{}, err
	}
	if validateGitOID(hintOID) == nil && validateExactGitInputs(canonicalSource, fetchURL) == nil && validateGitRef(ref) == nil {
		if localHex, ok := ResolveLocalFileRefCommit(fetchURL, ref); ok {
			if localHex == hintOID.Hex() {
				slog.Debug("resolved exact git ref (unchanged via local ref)", "source", redactSecrets(canonicalSource), "ref", ref, "algorithm", hintOID.Algorithm())
				return hintOID, nil
			}
			// Local ref moved; fall straight through to full fetch without extra ls-remote.
			return ResolveExactGitRefWithContext(ctx, canonicalSource, fetchURL, ref)
		}
		if matched, ok := lsRemoteMatchesCommitOID(ctx, fetchURL, ref, hintOID.Hex()); ok && matched {
			slog.Debug("resolved exact git ref (unchanged via ls-remote)", "source", redactSecrets(canonicalSource), "ref", ref, "algorithm", hintOID.Algorithm())
			return hintOID, nil
		}
	}
	return ResolveExactGitRefWithContext(ctx, canonicalSource, fetchURL, ref)
}

// RemoteRefMatchesCommitOID reports whether fetchURL's ref currently resolves
// unambiguously to wantHex. Local file:// URLs are resolved in pure Go without
// spawning git; remote URLs use a single lightweight git ls-remote check.
func RemoteRefMatchesCommitOID(ctx context.Context, fetchURL, ref, wantHex string) bool {
	if localHex, ok := ResolveLocalFileRefCommit(fetchURL, ref); ok {
		return localHex == wantHex
	}
	matched, ok := lsRemoteMatchesCommitOID(ctx, fetchURL, ref, wantHex)
	return ok && matched
}

func lsRemoteMatchesCommitOID(ctx context.Context, fetchURL, ref, wantHex string) (bool, bool) {
	var patterns []string
	if strings.HasPrefix(ref, "refs/") {
		patterns = []string{ref, ref + "^{}"}
	} else {
		patterns = []string{"refs/heads/" + ref, "refs/tags/" + ref, "refs/tags/" + ref + "^{}"}
	}
	env, _, err := gitAuthEnvironment(ctx, "", gitEnv(), fetchURL)
	if err != nil {
		return false, false
	}
	env, publicSource, err := gitCredentialEnvironment(env, fetchURL)
	if err != nil {
		return false, false
	}
	cmdArgs := []string{
		"-c", "protocol.ext.allow=never",
		"-c", "protocol.remote.allow=never",
		"-c", "protocol.file.allow=always",
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=/dev/null",
		"ls-remote", "--", publicSource,
	}
	cmdArgs = append(cmdArgs, patterns...)
	cmd := processstart.Detached(ctx, "git", cmdArgs...)
	cmd.Dir = os.TempDir()
	cmd.Env = env
	output, err := cmd.Output()
	if err != nil {
		return false, false
	}
	direct := make(map[string]string)
	peeled := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if line == "" {
			continue
		}
		oidHex, refName, ok := strings.Cut(line, "\t")
		if !ok || oidHex == "" || refName == "" {
			return false, false
		}
		if base, isPeeled := strings.CutSuffix(refName, "^{}"); isPeeled {
			peeled[base] = oidHex
		} else {
			direct[refName] = oidHex
		}
	}
	if len(direct) != 1 {
		return false, false
	}
	for base, oidHex := range direct {
		if p, hasPeeled := peeled[base]; hasPeeled {
			oidHex = p
		}
		return oidHex == wantHex, true
	}
	return false, false
}

func removeExactGitLooseRef(store, refName string) {
	loosePath := filepath.Join(store, filepath.FromSlash(refName))
	if info, err := os.Lstat(loosePath); err == nil && info.Mode().IsRegular() {
		if packed, packErr := os.ReadFile(filepath.Join(store, "packed-refs")); packErr != nil || !strings.Contains(string(packed), refName) {
			if os.Remove(loosePath) == nil {
				return
			}
		}
	}
	_ = runExactGitWithContext(context.Background(), store, "update-ref", "-d", refName)
}

func AcquireExactGit(canonicalSource, fetchURL string, oid GitOID) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), exactGitLockTimeout)
	defer cancel()
	return AcquireExactGitWithContext(ctx, canonicalSource, fetchURL, oid)
}

func AcquireExactGitWithContext(ctx context.Context, canonicalSource, fetchURL string, oid GitOID) (string, error) {
	return AcquireExactGitWithRootContext(ctx, canonicalSource, fetchURL, oid, ".")
}

func AcquireExactGitWithRootContext(ctx context.Context, canonicalSource, fetchURL string, oid GitOID, root string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := validateExactGitInputs(canonicalSource, fetchURL); err != nil {
		return "", err
	}
	if err := validateGitOID(oid); err != nil {
		return "", err
	}
	root, err := NormalizeExactGitRoot(root)
	if err != nil {
		return "", err
	}

	snapshot := exactGitSnapshotPathForRoot(canonicalSource, oid, root)
	fallbackToWhole := false
	err = withExactGitLock(ctx, snapshotKeyForRoot(canonicalSource, oid, root), func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		exists, err := validateExactGitDirectory(snapshot)
		if err != nil {
			return fmt.Errorf("validate exact git snapshot: %w", err)
		}
		if exists {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := verifyExactGitSnapshotForRootWithContext(ctx, snapshot, oid, root); err == nil {
				return nil
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if scope := exactGitVerificationScopeFrom(ctx); scope != nil {
				scope.dropSnapshot(snapshot, oid, root)
			}
			if err := quarantineExactGitSnapshot(snapshot); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := ensureExactGitObject(ctx, canonicalSource, fetchURL, oid); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		store := exactGitObjectStorePath(canonicalSource)
		if root != "." {
			isTree, err := exactGitObjectRootIsTreeWithContext(ctx, store, oid, root)
			if err != nil {
				return err
			}
			if !isTree {
				fallbackToWhole = true
				return nil
			}
		}
		return publishExactGitSnapshotWithRootContext(ctx, snapshot, store, oid, root)
	})
	if err != nil {
		return "", err
	}
	if fallbackToWhole {
		whole, err := AcquireExactGitWithContext(ctx, canonicalSource, fetchURL, oid)
		if err != nil {
			return "", err
		}
		if scope := exactGitVerificationScopeFrom(ctx); scope != nil {
			scope.recordSnapshot(whole, oid, root)
		}
		return whole, nil
	}
	slog.Debug("acquired exact git snapshot", "source", redactSecrets(canonicalSource), "oid", oid.String(), "root", root, "cache_path", snapshot)
	return snapshot, nil
}

func WithAcquiredExactGit(ctx context.Context, canonicalSource, fetchURL string, oid GitOID, consume func(string) error) error {
	return WithAcquiredExactGitRoot(ctx, canonicalSource, fetchURL, oid, ".", consume)
}

func WithAcquiredExactGitRoot(ctx context.Context, canonicalSource, fetchURL string, oid GitOID, root string, consume func(string) error) error {
	if consume == nil {
		return errors.New("exact git consumer is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateExactGitInputs(canonicalSource, fetchURL); err != nil {
		return err
	}
	if err := validateGitOID(oid); err != nil {
		return err
	}
	if !exactGitNamespaceLeaseHeld(ctx) {
		release, err := AcquireExactGitNamespaceLeaseWithContext(ctx)
		if err != nil {
			return err
		}
		defer release()
		ctx = ContextWithExactGitNamespaceLease(ctx)
	}
	path, err := AcquireExactGitWithRootContext(ctx, canonicalSource, fetchURL, oid, root)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return consume(path)
}

func OpenExactGit(canonicalSource string, oid GitOID) (string, error) {
	return OpenExactGitReadOnly(canonicalSource, oid)
}

func OpenExactGitReadOnly(canonicalSource string, oid GitOID) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), exactGitLockTimeout)
	defer cancel()
	return OpenExactGitReadOnlyWithContext(ctx, canonicalSource, oid)
}

// OpenExactGitReadOnlyWithContext validates an exact snapshot while holding a
// shared exact-cache namespace lease. The lease ends when this function
// returns; callers that need to consume the snapshot after validation should
// use LeaseExactGitReadOnlyWithContext or WithExactGitReadOnly instead.
func OpenExactGitReadOnlyWithContext(ctx context.Context, canonicalSource string, oid GitOID) (string, error) {
	path, release, err := LeaseExactGitReadOnlyWithContext(ctx, canonicalSource, oid)
	if err != nil {
		return "", err
	}
	release()
	return path, nil
}

// LeaseExactGitReadOnlyWithContext validates an exact snapshot and returns its
// path with a shared namespace lease. The caller must release the lease after
// every filesystem consumer has finished with the snapshot.
func LeaseExactGitReadOnlyWithContext(ctx context.Context, canonicalSource string, oid GitOID) (string, func(), error) {
	return LeaseExactGitReadOnlyWithRootContext(ctx, canonicalSource, oid, ".")
}

func LeaseExactGitReadOnlyWithRootContext(ctx context.Context, canonicalSource string, oid GitOID, root string) (string, func(), error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	if err := validateCanonicalSource(canonicalSource); err != nil {
		return "", nil, err
	}
	if err := validateGitOID(oid); err != nil {
		return "", nil, err
	}
	root, err := NormalizeExactGitRoot(root)
	if err != nil {
		return "", nil, err
	}
	path, err := availableExactGitSnapshotPath(canonicalSource, oid, root)
	if err != nil {
		return "", nil, err
	}
	verifyRoot := root
	if root != "." && path == exactGitSnapshotPath(canonicalSource, oid) {
		if err := requireExactGitRootDirectories(path, root); err != nil {
			verifyRoot = "."
		}
	}
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	// Avoid creating read-only lock state for a snapshot that is not present.
	// Once a snapshot exists, acquire the namespace lease before the definitive
	// validation so GC cannot remove it during verification or later use.
	if err := requireExactGitSnapshot(path, oid); err != nil {
		return "", nil, err
	}
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	if exactGitNamespaceLeaseHeld(ctx) {
		if err := openExactGitPathWithRootScopeWithContext(ctx, path, oid, verifyRoot, root); err != nil {
			return "", nil, err
		}
		return path, func() {}, nil
	}
	release, err := acquireExactGitReadOnlyFileLock(ctx, "namespace", unix.LOCK_SH)
	if err != nil {
		return "", nil, err
	}
	if err := ctx.Err(); err != nil {
		release()
		return "", nil, err
	}
	if err := openExactGitPathWithRootScopeWithContext(ctx, path, oid, verifyRoot, root); err != nil {
		release()
		return "", nil, err
	}
	return path, release, nil
}

func availableExactGitSnapshotPath(canonicalSource string, oid GitOID, root string) (string, error) {
	snapshot := exactGitSnapshotPathForRoot(canonicalSource, oid, root)
	exists, err := validateExactGitDirectory(snapshot)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrExactGitSnapshotUntrusted, err)
	}
	if exists {
		return snapshot, nil
	}
	if root != "." {
		whole := exactGitSnapshotPath(canonicalSource, oid)
		exists, err = validateExactGitDirectory(whole)
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrExactGitSnapshotUntrusted, err)
		}
		if exists {
			return whole, nil
		}
	}
	return "", fmt.Errorf("%w: %s", ErrExactGitSnapshotUnavailable, oid.String())
}

// WithExactGitReadOnly verifies an exact snapshot and runs consume while the
// shared exact-cache namespace lease is held. This prevents GC from deleting
// the verified snapshot between validation and its actual consumption.
func WithExactGitReadOnly(ctx context.Context, canonicalSource string, oid GitOID, consume func(string) error) error {
	return WithExactGitReadOnlyRoot(ctx, canonicalSource, oid, ".", consume)
}

func WithExactGitReadOnlyRoot(ctx context.Context, canonicalSource string, oid GitOID, root string, consume func(string) error) error {
	if consume == nil {
		return errors.New("exact git read-only consumer is required")
	}
	path, release, err := LeaseExactGitReadOnlyWithRootContext(ctx, canonicalSource, oid, root)
	if err != nil {
		return err
	}
	defer release()
	if err := ctx.Err(); err != nil {
		return err
	}
	return consume(path)
}

func requireExactGitSnapshot(path string, oid GitOID) error {
	exists, err := validateExactGitDirectory(path)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrExactGitSnapshotUntrusted, err)
	}
	if !exists {
		return fmt.Errorf("%w: %s", ErrExactGitSnapshotUnavailable, oid.String())
	}
	return nil
}

func openExactGitPathWithRootScopeWithContext(ctx context.Context, path string, oid GitOID, verifyRoot, scopeRoot string) error {
	exists, err := validateExactGitDirectory(path)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrExactGitSnapshotUntrusted, err)
	}
	if !exists {
		return fmt.Errorf("%w: %s", ErrExactGitSnapshotUnavailable, oid.String())
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return verifyExactGitSnapshotForRootScopeWithContext(ctx, path, oid, verifyRoot, scopeRoot)
}

func quarantineExactGitSnapshot(path string) error {
	quarantine := path + ".quarantine"
	if exists, err := validateExactGitDirectory(quarantine); err != nil {
		return fmt.Errorf("validate exact git quarantine: %w", err)
	} else if exists {
		if err := os.RemoveAll(quarantine); err != nil {
			return fmt.Errorf("remove prior exact git quarantine: %w", err)
		}
	}
	if err := os.Rename(path, quarantine); err != nil {
		return fmt.Errorf("quarantine untrusted exact git snapshot: %w", err)
	}
	if err := os.RemoveAll(quarantine); err != nil {
		return fmt.Errorf("remove exact git quarantine: %w", err)
	}
	return nil
}

func syncExactGitDirectory(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open directory %s for fsync: %w", dir, err)
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil {
		return fmt.Errorf("fsync directory %s: %w", dir, syncErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close directory %s after fsync: %w", dir, closeErr)
	}
	return nil
}

func publishRenamedDirectory(stage, destination string, syncDir func(string) error) error {
	if err := os.Rename(stage, destination); err != nil {
		return fmt.Errorf("publish directory %s: %w", destination, err)
	}
	if err := syncDir(filepath.Dir(destination)); err != nil {
		return fmt.Errorf("sync published directory parent %s: %w", filepath.Dir(destination), err)
	}
	return nil
}

func cloneExactGitObjectStoreWithContext(ctx context.Context, fetchURL, store string) error {
	if scope := exactGitVerificationScopeFrom(ctx); scope != nil {
		scope.dropStore(store)
	}
	parent := filepath.Dir(store)
	if err := prepareExactGitDirectory(parent); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".objects-stage-")
	if err != nil {
		return fmt.Errorf("create git object store staging directory: %w", err)
	}
	if err := os.Remove(stage); err != nil {
		return fmt.Errorf("prepare git object store staging path: %w", err)
	}
	defer func() { _ = os.RemoveAll(stage) }()
	if err := runExactGitWithContext(ctx, "", "clone", "--mirror", "--no-tags", "--", fetchURL, stage); err != nil {
		if isGitTransportFailure(err) {
			return err
		}
		return fmt.Errorf("clone git object store: %w", err)
	}
	if err := sanitizeExactGitConfigWithContext(ctx, stage); err != nil {
		return fmt.Errorf("sanitize git object store config: %w", err)
	}
	if _, ok := readExactGitLocalState(stage, true); !ok {
		if _, err := exactGitOutputWithContext(ctx, stage, "rev-parse", "--show-object-format"); err != nil {
			return fmt.Errorf("verify git object store format: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := publishRenamedDirectory(stage, store, syncExactGitDirectory); err != nil {
		return fmt.Errorf("publish git object store: %w", err)
	}
	// The published bytes were sanitized and format-verified on the staging
	// directory, so the store counts as sanitized for this command.
	if scope := exactGitVerificationScopeFrom(ctx); scope != nil {
		scope.recordStore(store)
	}
	return nil
}

func ensureExactGitObject(ctx context.Context, canonicalSource, fetchURL string, oid GitOID) error {
	return withExactGitKeyLock(ctx, sourceKey(canonicalSource), func() error {
		store := exactGitObjectStorePath(canonicalSource)
		exists, err := validateExactGitDirectory(store)
		if err != nil {
			return fmt.Errorf("validate git object store: %w", err)
		}
		if !exists {
			if err := prepareExactGitDirectory(filepath.Dir(store)); err != nil {
				return err
			}
			if err := runExactGitWithContext(ctx, "", "init", "--bare", "--object-format="+oid.Algorithm(), store); err != nil {
				return fmt.Errorf("initialize git object store: %w", err)
			}
			if scope := exactGitVerificationScopeFrom(ctx); scope != nil {
				scope.dropStore(store)
			}
		}
		if err := sanitizeExactGitConfigWithContext(ctx, store); err != nil {
			return fmt.Errorf("sanitize git object store config: %w", err)
		}
		var format string
		if state, ok := readExactGitLocalState(store, true); ok {
			format = state.objectFormat
		} else {
			format, err = exactGitOutputWithContext(ctx, store, "rev-parse", "--show-object-format")
			if err != nil {
				return fmt.Errorf("query git object format: %w", err)
			}
		}
		if format != oid.Algorithm() {
			return fmt.Errorf("%w: repository uses %s, lock declares %s", ErrGitOIDMismatch, format, oid.Algorithm())
		}
		if _, err := exactGitOutputWithContext(ctx, store, "cat-file", "-e", oid.Hex()+"^{commit}"); err == nil {
			return nil
		} else if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err := runExactGitWithContext(ctx, store, "fetch", "--force", "--no-tags", "--no-write-fetch-head", "--", fetchURL, oid.Hex()); err != nil {
			return fmt.Errorf("fetch exact git object %s: %w", oid.String(), err)
		}
		got, err := exactGitOutputWithContext(ctx, store, "rev-parse", "--verify", oid.Hex()+"^{commit}")
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil || got != oid.Hex() {
			return fmt.Errorf("%w: fetched object does not resolve to %s", ErrGitOIDMismatch, oid.String())
		}
		return nil
	})
}

func publishExactGitSnapshotWithRootContext(ctx context.Context, path, store string, oid GitOID, root string) error {
	parent := filepath.Dir(path)
	if err := prepareExactGitDirectory(parent); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".snapshot-stage-")
	if err != nil {
		return fmt.Errorf("create exact git staging directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(stage) }()
	if err := runExactGitWithContext(ctx, stage, "init", "--object-format="+oid.Algorithm()); err != nil {
		return fmt.Errorf("initialize exact git staging repository: %w", err)
	}
	if err := sanitizeExactGitConfigWithContext(ctx, stage); err != nil {
		return fmt.Errorf("sanitize exact git staging config: %w", err)
	}
	if err := runExactGitWithContext(ctx, stage, "fetch", "--force", "--no-tags", "--no-write-fetch-head", "--", store, oid.Hex()); err != nil {
		return fmt.Errorf("copy exact git object into snapshot: %w", err)
	}
	if root == "." {
		if err := runExactGitWithContext(ctx, stage, "checkout", "--detach", "--force", oid.Hex()); err != nil {
			return fmt.Errorf("checkout exact git object: %w", err)
		}
	} else {
		if err := runExactGitWithContext(ctx, stage, "update-ref", "--no-deref", "HEAD", oid.Hex()); err != nil {
			return fmt.Errorf("set exact git snapshot HEAD: %w", err)
		}
		if err := runExactGitWithContext(ctx, stage, "--literal-pathspecs", "checkout", oid.Hex(), "--", root); err != nil {
			return fmt.Errorf("checkout exact git root %q: %w", root, err)
		}
	}
	if err := verifyExactGitSnapshotForRootWithContext(ctx, stage, oid, root); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := publishRenamedDirectory(stage, path, syncExactGitDirectory); err != nil {
		return fmt.Errorf("publish exact git snapshot: %w", err)
	}
	// The staged directory passed verification above, so the published snapshot
	// counts as verified for the rest of this command.
	if scope := exactGitVerificationScopeFrom(ctx); scope != nil {
		scope.recordSnapshot(path, oid, root)
	}
	return nil
}

func verifyExactGitSnapshotForRootWithContext(ctx context.Context, path string, oid GitOID, root string) error {
	return verifyExactGitSnapshotForRootScopeWithContext(ctx, path, oid, root, root)
}

func verifyExactGitSnapshotForRootScopeWithContext(ctx context.Context, path string, oid GitOID, verifyRoot, scopeRoot string) error {
	scope := exactGitVerificationScopeFrom(ctx)
	if scope != nil && scope.snapshotVerified(path, oid, scopeRoot) {
		return nil
	}
	err := verifyExactGitSnapshotMetadataForRoot(ctx, path, oid, verifyRoot)
	if err == nil && scope != nil {
		scope.recordSnapshot(path, oid, scopeRoot)
	}
	return err
}

// exactGitVerifyHook runs whenever verifyExactGitSnapshotMetadataForRoot executes
// a full snapshot verification (local or subprocess). Nil in production; used by
// scope tests to count verifications without requiring git ls-tree subprocesses.
var exactGitVerifyHook func(path string)

func verifyExactGitSnapshotMetadataForRoot(ctx context.Context, path string, oid GitOID, root string) error {
	if exactGitVerifyHook != nil {
		exactGitVerifyHook(path)
	}
	localState, localOK := readExactGitLocalState(path, false)
	if localOK {
		if localState.objectFormat != oid.Algorithm() {
			return fmt.Errorf("%w: %w: repository uses %s, lock declares %s", ErrExactGitSnapshotUntrusted, ErrGitOIDMismatch, localState.objectFormat, oid.Algorithm())
		}
		if localState.head != oid.Hex() {
			return fmt.Errorf("%w: %w: HEAD is %q, want %q", ErrExactGitSnapshotUntrusted, ErrGitOIDMismatch, localState.head, oid.Hex())
		}
		// The canonical git directory location makes the worktree root the
		// snapshot path itself (design D5); no subprocess check is needed.
	} else {
		if err := validateExactGitConfigWithContext(ctx, path); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return fmt.Errorf("%w: %v", ErrExactGitSnapshotUntrusted, err)
		}
		format, err := exactGitOutputWithContext(ctx, path, "rev-parse", "--show-object-format")
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return fmt.Errorf("%w: query object format: %v", ErrExactGitSnapshotUntrusted, err)
		}
		if format != oid.Algorithm() {
			return fmt.Errorf("%w: %w: repository uses %s, lock declares %s", ErrExactGitSnapshotUntrusted, ErrGitOIDMismatch, format, oid.Algorithm())
		}
		head, err := exactGitOutputWithContext(ctx, path, "rev-parse", "--verify", "HEAD")
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
		}
		if err != nil || head != oid.Hex() {
			return fmt.Errorf("%w: %w: HEAD is %q, want %q", ErrExactGitSnapshotUntrusted, ErrGitOIDMismatch, head, oid.Hex())
		}
		top, err := exactGitOutputWithContext(ctx, path, "rev-parse", "--show-toplevel")
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return fmt.Errorf("%w: query worktree root: %v", ErrExactGitSnapshotUntrusted, err)
		}
		pathAbs, pathErr := filepath.EvalSymlinks(path)
		topAbs, topErr := filepath.EvalSymlinks(top)
		if pathErr != nil || topErr != nil || pathAbs != topAbs {
			return fmt.Errorf("%w: worktree root differs from snapshot path", ErrExactGitSnapshotUntrusted)
		}
	}
	var preloaded map[string]exactGitTreeEntry
	if localOK {
		if entries, ok := readExactGitTrackedTreeLocal(localState.gitDir, oid.Algorithm(), oid.Hex(), root); ok {
			preloaded = entries
		}
	}
	if err := verifyExactGitTrackedTreeAtRootWithExpected(ctx, path, oid.Algorithm(), root, preloaded); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("%w: worktree differs from exact commit: %v", ErrExactGitSnapshotUntrusted, err)
	}
	return nil
}

type exactGitTreeEntry struct {
	mode string
	oid  string
}

type exactGitHashJob struct {
	path string
	rel  string
	want exactGitTreeEntry
}

func sanitizeExactGitConfigWithContext(ctx context.Context, repo string) error {
	scope := exactGitVerificationScopeFrom(ctx)
	if scope != nil && scope.storeVerified(repo) {
		return nil
	}
	if err := sanitizeExactGitConfig(ctx, repo); err != nil {
		return err
	}
	if scope != nil {
		scope.recordStore(repo)
	}
	return nil
}

func sanitizeExactGitConfig(ctx context.Context, repo string) error {
	if err := os.Chmod(repo, 0o700); err != nil {
		return fmt.Errorf("secure repository directory: %w", err)
	}
	// The repository layout decides which canonical form the fast path reads:
	// a worktree repository keeps its metadata under .git, an object store is
	// itself the git directory.
	bare := true
	if info, err := os.Lstat(filepath.Join(repo, ".git")); err == nil && info.IsDir() {
		bare = false
	}
	if sanitizeCanonicalExactGitConfigLocal(repo, bare) {
		return nil
	}
	output, err := exactGitBytesWithContext(ctx, repo, "config", "--local", "--name-only", "--list")
	if err != nil {
		return fmt.Errorf("inspect repository-local config: %w", err)
	}
	hasOrigin := false
	invalidKey := ""
	for _, key := range strings.Fields(string(output)) {
		lower := strings.ToLower(key)
		switch {
		case exactGitConfigKeyAllowed(lower):
		case lower == "remote.origin.url" || lower == "remote.origin.fetch" || lower == "remote.origin.mirror" || lower == "remote.origin.tagopt":
			hasOrigin = true
		default:
			if invalidKey == "" {
				invalidKey = key
			}
		}
	}
	if hasOrigin {
		if err := runExactGitWithContext(ctx, repo, "config", "--local", "--remove-section", "remote.origin"); err != nil {
			return fmt.Errorf("remove repository origin: %w", err)
		}
	}
	if err := removeExactGitMetadataWithContext(ctx, repo, "FETCH_HEAD"); err != nil {
		return err
	}
	if invalidKey != "" {
		return fmt.Errorf("repository-local config key %q is not allowed", invalidKey)
	}
	configPath, err := exactGitOutputWithContext(ctx, repo, "rev-parse", "--git-path", "config")
	if err != nil {
		return fmt.Errorf("locate repository-local config: %w", err)
	}
	if !filepath.IsAbs(configPath) {
		configPath = filepath.Join(repo, configPath)
	}
	info, err := os.Lstat(configPath)
	if err != nil {
		return fmt.Errorf("inspect repository-local config: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("repository-local config is not a regular file")
	}
	if err := os.Chmod(configPath, 0o600); err != nil {
		return fmt.Errorf("secure repository-local config: %w", err)
	}
	return validateExactGitConfigWithContext(ctx, repo)
}

func removeExactGitMetadataWithContext(ctx context.Context, repo, name string) error {
	path, err := exactGitOutputWithContext(ctx, repo, "rev-parse", "--git-path", name)
	if err != nil {
		return fmt.Errorf("locate repository metadata %s: %w", name, err)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(repo, path)
	}
	rel, err := filepath.Rel(repo, filepath.Clean(path))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("repository metadata %s escapes repository", name)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove repository metadata %s: %w", name, err)
	}
	return nil
}

func validateExactGitConfigWithContext(ctx context.Context, repo string) error {
	output, err := exactGitBytesWithContext(ctx, repo, "config", "--local", "--name-only", "--list")
	if err != nil {
		return fmt.Errorf("inspect repository-local config: %w", err)
	}
	for _, key := range strings.Fields(string(output)) {
		if !exactGitConfigKeyAllowed(strings.ToLower(key)) {
			return fmt.Errorf("repository-local config key %q is not allowed", key)
		}
	}
	configPath, err := exactGitOutputWithContext(ctx, repo, "rev-parse", "--git-path", "config")
	if err != nil {
		return fmt.Errorf("locate repository-local config: %w", err)
	}
	if !filepath.IsAbs(configPath) {
		configPath = filepath.Join(repo, configPath)
	}
	info, err := os.Lstat(configPath)
	if err != nil {
		return fmt.Errorf("inspect repository-local config: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("repository-local config is not a regular file")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("repository-local config mode %o is not private", info.Mode().Perm())
	}
	return nil
}

func verifyExactGitTrackedTreeWithContext(ctx context.Context, root, algorithm string) error {
	return verifyExactGitTrackedTreeAtRootWithContext(ctx, root, algorithm, ".")
}

func verifyExactGitTrackedTreeAtRootWithContext(ctx context.Context, snapshot, algorithm, configuredRoot string) error {
	return verifyExactGitTrackedTreeAtRootWithExpected(ctx, snapshot, algorithm, configuredRoot, nil)
}

func verifyExactGitTrackedTreeAtRootWithExpected(ctx context.Context, snapshot, algorithm, configuredRoot string, expected map[string]exactGitTreeEntry) error {
	if expected == nil {
		args := []string{"ls-tree", "-rz", "--full-tree", "-r", "HEAD"}
		if configuredRoot != "." {
			args = append([]string{"--literal-pathspecs"}, args...)
			args = append(args, "--", configuredRoot)
		}
		output, err := exactGitBytesWithContext(ctx, snapshot, args...)
		if err != nil {
			return err
		}
		expected = make(map[string]exactGitTreeEntry)
		for _, record := range strings.Split(string(output), "\x00") {
			if record == "" {
				continue
			}
			header, name, ok := strings.Cut(record, "\t")
			fields := strings.Fields(header)
			if !ok || len(fields) != 3 || fields[1] != "blob" || name == "" {
				return errors.New("unsupported or malformed tracked tree entry")
			}
			expected[filepath.FromSlash(name)] = exactGitTreeEntry{mode: fields[0], oid: fields[2]}
		}
	}
	walkRoot := snapshot
	if configuredRoot != "." {
		if err := requireExactGitRootDirectories(snapshot, configuredRoot); err != nil {
			return err
		}
		walkRoot = filepath.Join(snapshot, filepath.FromSlash(configuredRoot))
	}
	seen := make(map[string]struct{}, len(expected))
	jobs := make([]exactGitHashJob, 0, len(expected))
	err := filepath.WalkDir(walkRoot, func(candidate string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(snapshot, candidate)
		if err != nil {
			return err
		}
		if rel == ".git" {
			return filepath.SkipDir
		}
		if rel == "." || entry.IsDir() {
			return nil
		}
		want, ok := expected[rel]
		if !ok {
			return fmt.Errorf("unexpected path %q", rel)
		}
		entryType := entry.Type()
		switch want.mode {
		case "100644", "100755":
			// hashJob opens with O_NOFOLLOW and verifies IsRegular() and the
			// executable bit on the opened descriptor; reject symlinks/specials
			// eagerly when readdir already supplies the file type.
			if entryType != 0 && !entryType.IsRegular() {
				return fmt.Errorf("mode mismatch at %q", rel)
			}
		case "120000":
			if entryType&os.ModeSymlink == 0 {
				info, err := os.Lstat(candidate)
				if err != nil {
					return err
				}
				if info.Mode()&os.ModeSymlink == 0 {
					return fmt.Errorf("mode mismatch at %q", rel)
				}
			}
		default:
			return fmt.Errorf("unsupported mode %q at %q", want.mode, rel)
		}
		seen[rel] = struct{}{}
		jobs = append(jobs, exactGitHashJob{path: candidate, rel: rel, want: want})
		return nil
	})
	if err != nil {
		return err
	}
	if len(seen) != len(expected) {
		return errors.New("tracked path is missing")
	}
	return hashExactGitTrackedEntries(ctx, algorithm, jobs)
}

func requireExactGitRootDirectories(snapshot, root string) error {
	current := snapshot
	for _, component := range strings.Split(root, "/") {
		current = filepath.Join(current, component)
		info, err := os.Lstat(current)
		if err != nil {
			return fmt.Errorf("configured root component %q is unavailable: %w", current, err)
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("configured root component %q is not a real directory", current)
		}
	}
	return nil
}

func hashExactGitTrackedEntries(ctx context.Context, algorithm string, jobs []exactGitHashJob) error {
	hashJob := func(job exactGitHashJob) error {
		var actual string
		switch job.want.mode {
		case "100644", "100755":
			fd, err := unix.Open(job.path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
			if err != nil {
				return err
			}
			file := os.NewFile(uintptr(fd), job.path)
			info, err := file.Stat()
			if err == nil {
				if !info.Mode().IsRegular() || (job.want.mode == "100755") != (info.Mode().Perm()&0o111 != 0) {
					err = fmt.Errorf("mode mismatch at %q", job.rel)
				} else {
					actual, err = gitBlobOID(algorithm, file, info.Size())
				}
			}
			closeErr := file.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
		case "120000":
			target, err := os.Readlink(job.path)
			if err != nil {
				return err
			}
			actual, err = gitBlobOID(algorithm, strings.NewReader(target), int64(len(target)))
			if err != nil {
				return err
			}
		}
		if actual != job.want.oid {
			return fmt.Errorf("content mismatch at %q", job.rel)
		}
		return nil
	}
	workerCount := min(runtime.GOMAXPROCS(0), len(jobs))
	workerCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var firstErr error
	var once sync.Once
	var wg sync.WaitGroup
	var next atomic.Int64
	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if workerCtx.Err() != nil {
					return
				}
				i := int(next.Add(1) - 1)
				if i >= len(jobs) {
					return
				}
				if err := hashJob(jobs[i]); err != nil {
					once.Do(func() { firstErr = err; cancel() })
					return
				}
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	return firstErr
}

func gitBlobOID(algorithm string, reader io.Reader, size int64) (string, error) {
	var h hash.Hash
	if algorithm == "sha256" {
		h = sha256.New()
	} else {
		h = sha1.New()
	}
	_, _ = h.Write([]byte("blob " + strconv.FormatInt(size, 10) + "\x00"))
	copied, err := io.Copy(h, reader)
	if err != nil {
		return "", fmt.Errorf("hash git blob: %w", err)
	}
	if copied != size {
		return "", fmt.Errorf("%w: read %d bytes, expected %d", errGitBlobSizeMismatch, copied, size)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func AcquireExactGitNamespaceLease() (func(), error) {
	ctx, cancel := context.WithTimeout(context.Background(), exactGitLockTimeout)
	defer cancel()
	return AcquireExactGitNamespaceLeaseWithContext(ctx)
}

func AcquireExactGitNamespaceLeaseWithContext(ctx context.Context) (func(), error) {
	return acquireExactGitFileLock(ctx, "namespace", unix.LOCK_SH)
}

// AcquireExactGitNamespaceReadOnlyLeaseWithContext opens existing coordination
// state without creating or changing any cache entry or metadata. It fails
// closed when mutating cache acquisition has not prepared that state yet.
func AcquireExactGitNamespaceReadOnlyLeaseWithContext(ctx context.Context) (func(), error) {
	if exactGitNamespaceLeaseHeld(ctx) {
		return func() {}, nil
	}
	return acquireExactGitReadOnlyFileLock(ctx, "namespace", unix.LOCK_SH)
}

func withExactGitLock(ctx context.Context, key string, fn func() error) error {
	return withExactGitFileLock(ctx, "namespace", unix.LOCK_SH, func() error {
		return withExactGitKeyLock(ctx, key, fn)
	})
}

func withExactGitKeyLock(ctx context.Context, key string, fn func() error) error {
	return withExactGitFileLock(ctx, key, unix.LOCK_EX, fn)
}

func withExactGitExclusiveLock(ctx context.Context, fn func() error) error {
	return withExactGitFileLock(ctx, "namespace", unix.LOCK_EX, fn)
}

// WithExactGitNamespaceExclusiveLease runs fn under the exclusive exact-git
// namespace lease so a multi-phase garbage collection sees one reachability
// generation (config/lock publication holds the shared lease). fn's context
// marks the held lease so nested namespace acquisitions reuse it.
func WithExactGitNamespaceExclusiveLease(ctx context.Context, fn func(context.Context) error) error {
	if exactGitNamespaceExclusiveHeld(ctx) {
		return fn(ctx)
	}
	return withExactGitExclusiveLock(ctx, func() error {
		return fn(context.WithValue(ctx, exactGitNamespaceExclusiveContextKey{}, true))
	})
}

func withExactGitFileLock(ctx context.Context, key string, operation int, fn func() error) error {
	release, err := acquireExactGitFileLock(ctx, key, operation)
	if err != nil {
		return err
	}
	defer release()
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn()
}

var ErrExactGitLockTimeout = errors.New("exact git cache lock timeout")

func acquireExactGitFileLock(ctx context.Context, key string, operation int) (func(), error) {
	return acquireExactGitFileLockMode(ctx, key, operation, false)
}

func acquireExactGitReadOnlyFileLock(ctx context.Context, key string, operation int) (func(), error) {
	return acquireExactGitFileLockMode(ctx, key, operation, true)
}

func acquireExactGitFileLockMode(ctx context.Context, key string, operation int, readOnly bool) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(ErrExactGitLockTimeout, err)
	}
	if key == "namespace" && exactGitNamespaceExclusiveHeld(ctx) {
		// The held lease already excludes every other participant; flocking again would deadlock.
		return func() {}, nil
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, exactGitLockTimeout)
		defer cancel()
	}
	lockDir := filepath.Join(exactGitRoot(), "locks")
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(ErrExactGitLockTimeout, err)
	}
	if readOnly {
		exists, validateErr := validateExactGitDirectory(lockDir)
		if validateErr != nil {
			return nil, fmt.Errorf("%w: validate lock directory: %w", ErrExactGitCoordinationUnavailable, validateErr)
		}
		if !exists {
			return nil, fmt.Errorf("%w: lock directory is missing", ErrExactGitCoordinationUnavailable)
		}
		if validateErr := validateExactGitCoordinationDirectories(lockDir); validateErr != nil {
			return nil, fmt.Errorf("%w: %w", ErrExactGitCoordinationUnavailable, validateErr)
		}
	} else if err := prepareExactGitDirectory(lockDir); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(ErrExactGitLockTimeout, err)
	}
	path := filepath.Join(lockDir, key+".lock")
	flags := unix.O_CREAT | unix.O_RDWR | unix.O_CLOEXEC | unix.O_NOFOLLOW
	if readOnly {
		flags = unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW
	}
	fd, err := unix.Open(path, flags, 0o600)
	if err != nil {
		if readOnly {
			return nil, fmt.Errorf("%w: open lock file: %w", ErrExactGitCoordinationUnavailable, err)
		}
		return nil, fmt.Errorf("open exact git lock: %w", err)
	}
	file := os.NewFile(uintptr(fd), path)
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("inspect exact git lock: %w", err)
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG {
		_ = file.Close()
		if readOnly {
			return nil, fmt.Errorf("%w: lock file is not regular", ErrExactGitCoordinationUnavailable)
		}
		return nil, errors.New("exact git lock is not a regular file")
	}
	if readOnly && (stat.Uid != uint32(unix.Geteuid()) || stat.Mode&0o077 != 0) {
		_ = file.Close()
		return nil, fmt.Errorf("%w: lock file has unsafe ownership or permissions", ErrExactGitCoordinationUnavailable)
	}
	if !readOnly {
		if err := unix.Fchmod(fd, 0o600); err != nil {
			_ = file.Close()
			return nil, fmt.Errorf("secure exact git lock: %w", err)
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			_ = file.Close()
			return nil, errors.Join(ErrExactGitLockTimeout, err)
		}
		err := unix.Flock(fd, operation|unix.LOCK_NB)
		if err == nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				_ = unix.Flock(fd, unix.LOCK_UN)
				_ = file.Close()
				return nil, errors.Join(ErrExactGitLockTimeout, ctxErr)
			}
			break
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) && !errors.Is(err, unix.EINTR) {
			_ = file.Close()
			return nil, fmt.Errorf("lock exact git cache: %w", err)
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			_ = file.Close()
			return nil, errors.Join(ErrExactGitLockTimeout, ctx.Err())
		case <-timer.C:
		}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = unix.Flock(fd, unix.LOCK_UN)
			_ = file.Close()
		})
	}, nil
}

func validateExactGitCoordinationDirectories(path string) error {
	root := exactGitRoot()
	for current := path; ; current = filepath.Dir(current) {
		var stat unix.Stat_t
		if err := unix.Lstat(current, &stat); err != nil {
			return fmt.Errorf("inspect coordination directory %q: %w", current, err)
		}
		if stat.Mode&unix.S_IFMT != unix.S_IFDIR || stat.Uid != uint32(unix.Geteuid()) || stat.Mode&0o077 != 0 {
			return fmt.Errorf("coordination directory %q has unsafe type, ownership, or permissions", current)
		}
		if current == root {
			return nil
		}
	}
}

func prepareExactGitDirectory(path string) error {
	if _, err := validateExactGitDirectory(path); err != nil {
		return fmt.Errorf("validate exact git cache path: %w", err)
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("create exact git cache path: %w", err)
	}
	root := exactGitRoot()
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("exact git cache path %q escapes root", path)
	}
	for current := path; ; current = filepath.Dir(current) {
		if err := os.Chmod(current, 0o700); err != nil {
			return fmt.Errorf("secure exact git cache path: %w", err)
		}
		if current == root {
			break
		}
	}
	_, err = validateExactGitDirectory(path)
	return err
}

func validateExactGitDirectory(path string) (bool, error) {
	cacheRoot := CacheDir()
	boundary := cacheRoot
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		boundary = home
	}
	if err := ValidateDirectoryAncestry(boundary, cacheRoot); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err := ValidateDirectoryAncestry(cacheRoot, path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return false, fmt.Errorf("path %q is not a trusted directory", path)
	}
	return true, nil
}

func validateExactGitInputs(canonicalSource, fetchURL string) error {
	if err := validateCanonicalSource(canonicalSource); err != nil {
		return err
	}
	if err := validateGitURL(fetchURL); err != nil {
		return fmt.Errorf("validate fetch url: %w", err)
	}
	return nil
}

func validateCanonicalSource(source string) error {
	if strings.TrimSpace(source) == "" || source != strings.TrimSpace(source) {
		return errors.New("canonical git source is required and must be trimmed")
	}
	for _, c := range source {
		if c < 0x20 || c == 0x7f {
			return errors.New("canonical git source contains a control character")
		}
	}
	return nil
}

func exactGitBytesWithContext(ctx context.Context, repoDir string, args ...string) ([]byte, error) {
	args = append([]string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null"}, args...)
	output, err := execGitContext(ctx, repoDir, args)
	if err != nil {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if isGitTransportFailure(err) {
			return nil, err
		}
		message := redactSecrets(strings.TrimSpace(string(output)))
		if message != "" {
			message = strings.SplitN(message, "\n", 2)[0]
			return nil, fmt.Errorf("git %s: %w: %s", strings.Join(redactArgs(args), " "), err, truncateGitError(message))
		}
		return nil, fmt.Errorf("git %s: %w", strings.Join(redactArgs(args), " "), err)
	}
	return output, nil
}

func exactGitOutputWithContext(ctx context.Context, repoDir string, args ...string) (string, error) {
	output, err := exactGitBytesWithContext(ctx, repoDir, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

func runExactGitWithContext(ctx context.Context, repoDir string, args ...string) error {
	args = append([]string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null"}, args...)
	output, err := execGitContext(ctx, repoDir, args)
	if err == nil {
		return nil
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if isGitTransportFailure(err) {
		return err
	}
	message := redactSecrets(strings.TrimSpace(string(output)))
	if message != "" {
		message = strings.SplitN(message, "\n", 2)[0]
		return fmt.Errorf("git %s: %w: %s", strings.Join(redactArgs(args), " "), err, truncateGitError(message))
	}
	return fmt.Errorf("git %s: %w", strings.Join(redactArgs(args), " "), err)
}

func exactGitRoot() string {
	return filepath.Join(CacheDir(), exactGitCacheDirName)
}

func exactGitObjectStorePath(canonicalSource string) string {
	return filepath.Join(exactGitRoot(), "objects", sourceKey(canonicalSource)+".git")
}

func exactGitSnapshotPath(canonicalSource string, oid GitOID) string {
	return exactGitSnapshotPathForRoot(canonicalSource, oid, ".")
}

func exactGitSnapshotPathForRoot(canonicalSource string, oid GitOID, root string) string {
	return filepath.Join(exactGitRoot(), "snapshots", snapshotKeyForRoot(canonicalSource, oid, root))
}

// AvailableExactGitSnapshotPath returns the on-disk snapshot directory path
// currently holding (canonicalSource, oid, root), preferring a root-scoped
// snapshot and falling back to a whole-repository snapshot.
func AvailableExactGitSnapshotPath(canonicalSource string, oid GitOID, root string) (string, error) {
	return availableExactGitSnapshotPath(canonicalSource, oid, root)
}

func sourceKey(canonicalSource string) string {
	sum := sha256.Sum256([]byte(canonicalSource))
	return hex.EncodeToString(sum[:])
}

func snapshotKey(canonicalSource string, oid GitOID) string {
	sum := sha256.Sum256([]byte(canonicalSource + "\x00" + oid.String()))
	return hex.EncodeToString(sum[:])
}

func snapshotKeyForRoot(canonicalSource string, oid GitOID, root string) string {
	if root == "." {
		return snapshotKey(canonicalSource, oid)
	}
	sum := sha256.Sum256([]byte(canonicalSource + "\x00" + oid.String() + "\x00" + root))
	return hex.EncodeToString(sum[:])
}

// NormalizeExactGitRoot validates and cleans a configured repository root.
func NormalizeExactGitRoot(root string) (string, error) {
	if strings.Contains(root, `\`) || strings.ContainsRune(root, '\x00') || path.IsAbs(root) {
		return "", fmt.Errorf("invalid exact git root %q", root)
	}
	clean := path.Clean(root)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("exact git root escapes the repository: %q", root)
	}
	return clean, nil
}

func exactGitObjectRootIsTreeWithContext(ctx context.Context, store string, oid GitOID, root string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	kind, err := exactGitOutputWithContext(ctx, store, "cat-file", "-t", oid.Hex()+":"+root)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return false, ctxErr
		}
		return false, nil
	}
	return kind == "tree", nil
}

func activeExactGitSources(urls []string) (map[string]struct{}, error) {
	sources := make(map[string]struct{})
	for i, raw := range urls {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		source, err := lockfile.CanonicalGitConfigURL(raw)
		if err != nil {
			return nil, fmt.Errorf("validate exact git reachability source %d: %w", i, err)
		}
		sources[sourceKey(source)] = struct{}{}
	}
	return sources, nil
}

func garbageCollectExactGitWithContext(ctx context.Context, dryRun bool, locks []lockfile.Document) (result GCResult, resultErr error) {
	started := time.Now()
	var reachable map[string]struct{}
	slog.Debug("exact git cache garbage collection started", "dry_run", dryRun, "lock_layers", len(locks))
	defer func() {
		attrs := []any{"dry_run", dryRun, "reachable", len(reachable), "removed", len(result.Removed), "duration_ms", time.Since(started).Milliseconds()}
		if resultErr != nil {
			attrs = append(attrs, "error", resultErr)
			slog.Error("exact git cache garbage collection failed", attrs...)
			return
		}
		slog.Debug("exact git cache garbage collection completed", attrs...)
	}()
	resultErr = withExactGitExclusiveLock(ctx, func() error {
		var err error
		result, reachable, err = garbageCollectExactGitUnderLease(ctx, dryRun, locks, nil)
		return err
	})
	slices.Sort(result.Removed)
	return result, resultErr
}

// garbageCollectExactGitUnderLease derives reachability and removes candidates
// while the caller holds the exclusive exact-cache namespace lease.
func garbageCollectExactGitUnderLease(ctx context.Context, dryRun bool, locks []lockfile.Document, sources map[string]struct{}) (result GCResult, reachable map[string]struct{}, resultErr error) {
	reachable = make(map[string]struct{})
	if sources == nil {
		sources = make(map[string]struct{})
	}
	for i, doc := range locks {
		if err := lockfile.Validate(doc); err != nil {
			return result, reachable, fmt.Errorf("validate exact git reachability lock %d: %w", i, err)
		}
		for _, registry := range doc.Registries {
			oid, err := ParseGitOID(registry.Commit.String())
			if err != nil {
				return result, reachable, err
			}
			source, err := lockfile.CanonicalGitURL(registry.URL)
			if err != nil {
				return result, reachable, err
			}
			sources[sourceKey(source)] = struct{}{}
			reachable[snapshotKey(registry.URL, oid)] = struct{}{}
			for _, root := range registry.Roots {
				rootPath, err := NormalizeExactGitRoot(root.Path)
				if err != nil {
					return result, reachable, fmt.Errorf("validate exact git reachable root %q: %w", root.Path, err)
				}
				reachable[snapshotKeyForRoot(registry.URL, oid, rootPath)] = struct{}{}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return result, reachable, err
	}
	roots := []struct {
		path   string
		stage  string
		suffix string
		active map[string]struct{}
	}{
		{path: filepath.Join(exactGitRoot(), "objects"), stage: ".objects-stage-", suffix: ".git", active: sources},
		{path: filepath.Join(exactGitRoot(), "snapshots"), stage: ".snapshot-stage-", active: reachable},
	}
	for _, root := range roots {
		exists, err := validateExactGitDirectory(root.path)
		if err != nil {
			return result, reachable, fmt.Errorf("validate exact git GC root %q: %w", root.path, err)
		}
		if !exists {
			continue
		}
		entries, err := os.ReadDir(root.path)
		if err != nil {
			return result, reachable, fmt.Errorf("read exact git GC root %q: %w", root.path, err)
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return result, reachable, err
			}
			key := strings.TrimSuffix(entry.Name(), root.suffix)
			_, retained := root.active[key]
			removable := strings.HasPrefix(entry.Name(), root.stage) || strings.HasSuffix(entry.Name(), root.suffix) && len(key) == sha256.Size*2 && isHex(key) && !retained
			if !removable {
				continue
			}
			candidate := filepath.Join(root.path, entry.Name())
			info, err := os.Lstat(candidate)
			if err != nil {
				return result, reachable, fmt.Errorf("inspect exact git GC candidate %q: %w", candidate, err)
			}
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return result, reachable, fmt.Errorf("exact git GC candidate %q is not a trusted directory", candidate)
			}
			if err := ValidateDirectoryAncestry(exactGitRoot(), candidate); err != nil {
				return result, reachable, fmt.Errorf("validate exact git GC candidate %q: %w", candidate, err)
			}
			if !dryRun {
				if err := os.RemoveAll(candidate); err != nil {
					return result, reachable, fmt.Errorf("remove exact git GC candidate %q: %w", candidate, err)
				}
			}
			result.Removed = append(result.Removed, candidate)
		}
	}
	return result, reachable, nil
}
