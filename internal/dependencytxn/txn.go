package dependencytxn

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"golang.org/x/sys/unix"
)

// StateDir returns the durable dependency-transaction state directory,
// following the shared XDG/home policy: an absolute XDG_STATE_HOME (resolved
// through existing parents) wins, otherwise ~/.local/state under the resolved
// home directory.
func StateDir() (string, error) {
	if root := os.Getenv("XDG_STATE_HOME"); root != "" {
		if !filepath.IsAbs(root) {
			return "", errors.New("XDG_STATE_HOME must be absolute")
		}
		canonical, err := canonicalizeStatePath(root)
		if err != nil {
			return "", err
		}
		return filepath.Join(canonical, "agent-marketplace", "dependencies"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	canonical, err := filepath.EvalSymlinks(home)
	if err == nil {
		home = canonical
	}
	return filepath.Join(home, ".local", "state", "agent-marketplace", "dependencies"), nil
}

// canonicalizeStatePath resolves a possibly nonexistent path through its
// nearest existing ancestor so symlinks in existing components are honored.
func canonicalizeStatePath(name string) (string, error) {
	missing := []string{}
	current := filepath.Clean(name)
	for {
		canonical, err := filepath.EvalSymlinks(current)
		if err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				canonical = filepath.Join(canonical, missing[i])
			}
			return canonical, nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}

var (
	ErrGenerationConflict       = errors.New("dependency transaction: generation conflict")
	ErrUnsafePath               = errors.New("dependency transaction: unsafe path")
	ErrRecoveryBlocked          = errors.New("dependency transaction: recovery blocked")
	ErrRecoveryRequired   error = codedSentinel{
		code:    "dependency.recovery-required",
		message: "dependency.recovery-required: pending transaction; run sync or lock without --locked, --offline, or --check to recover",
	}
	ErrLockTimeout       = errors.New("dependency transaction: lock timeout")
	ErrCommitScopeClosed = errors.New("dependency transaction: commit scope is closed")
)

type codedSentinel struct {
	code    string
	message string
}

func (e codedSentinel) Error() string          { return e.message }
func (e codedSentinel) DiagnosticCode() string { return e.code }

type Generation struct {
	Exists bool
	Digest string
}

type NamespaceExpectation struct {
	ScopePath    string `json:"scope_path"`
	ScopeDevice  uint64 `json:"scope_device"`
	ScopeInode   uint64 `json:"scope_inode"`
	ParentDevice uint64 `json:"parent_device"`
	ParentInode  uint64 `json:"parent_inode"`
}

type DesiredFile struct {
	Path     string
	Expected Generation
	// ExpectedMode is an optional compare-and-swap precondition for the
	// destination's permission bits. Zero preserves compatibility with callers
	// that predate mode-aware transactions; transaction participants that read
	// an existing destination should provide its mode.
	ExpectedMode       fs.FileMode
	ExpectedLinkTarget string
	Namespace          *NamespaceExpectation
	Bytes              []byte
	Mode               fs.FileMode
	Delete             bool
}

type ReadAssertion struct {
	Path          string     `json:"path"`
	RequestedPath string     `json:"requested_path"`
	Expected      Generation `json:"expected"`
}

type Result struct {
	Changed []string
}

type CommitScope func(context.Context, func() (Result, error)) (Result, error)

type CommittedScopeError struct {
	Err error
}

func (e *CommittedScopeError) Error() string {
	return "dependency changes committed; cleanup failed: " + e.Err.Error()
}

func (e *CommittedScopeError) Unwrap() error { return e.Err }

type FaultStage string

const (
	FaultAfterLocks            FaultStage = "after-locks"
	FaultAfterCAS              FaultStage = "after-cas"
	FaultAfterStage            FaultStage = "after-stage"
	FaultAfterJournal          FaultStage = "after-journal"
	FaultBeforePublish         FaultStage = "before-publish"
	FaultAfterPublish          FaultStage = "after-publish"
	FaultAfterFinalize         FaultStage = "after-finalize"
	FaultPlaceAfterStage       FaultStage = "place-after-stage"
	FaultPlaceAfterDirectory   FaultStage = "place-after-directory"
	FaultPlaceBeforePublish    FaultStage = "place-before-publish"
	FaultPlaceAfterPublish     FaultStage = "place-after-publish"
	FaultPlaceAfterOwnership   FaultStage = "place-after-ownership"
	FaultPlaceAfterPrune       FaultStage = "place-after-prune"
	FaultRegisterBeforeCommand FaultStage = "register-before-command"
	FaultRegisterAfterCommand  FaultStage = "register-after-command"
)

type FaultPoint struct {
	Stage FaultStage
	Index int
	Path  string
}

type FaultHook func(FaultPoint) error

// defaultFault is always nil in production builds. The e2e build tag installs
// a process-crash hook (fault_e2e.go) so built-binary tests can interrupt a
// real publication; WithFaultHook still overrides it.
var defaultFault FaultHook

type Option func(*options)

// PlaceSafetyBackup binds a safety snapshot to one aggregate write in a place journal.
type PlaceSafetyBackup struct {
	StateRoot    string
	Root         string
	RootIdentity fsboundary.Identity
	Path         string
	ID           string
	Expected     Generation
}

// PlaceSafetyBackups provides transactional safety backup callbacks for place aggregates.
type PlaceSafetyBackups struct {
	WithRoot  func(context.Context, PlaceSafetyBackup, func(PlaceSafetyBackups) error) error
	Prepare   func(PlaceSafetyBackup, []byte) error
	Published func(PlaceSafetyBackup) error
	Retain    func(PlaceSafetyBackup) error
	Abandon   func(PlaceSafetyBackup) error
}

type options struct {
	fault           FaultHook
	syncDir         func(string) error
	syncPruneParent func(*fsboundary.Dir) error
	reads           []ReadAssertion
	scope           CommitScope
	placeSafety     PlaceSafetyBackups
}

// WithPlaceSafetyBackups installs the callbacks required for place aggregate writes.
func WithPlaceSafetyBackups(backups PlaceSafetyBackups) Option {
	return func(o *options) { o.placeSafety = backups }
}

func WithCommitScope(scope CommitScope) Option {
	return func(o *options) { o.scope = scope }
}

func WithReadAssertions(reads []ReadAssertion) Option {
	return func(o *options) { o.reads = append(o.reads, reads...) }
}

func WithFaultHook(hook FaultHook) Option {
	return func(o *options) { o.fault = hook }
}

// WithFsyncDir replaces directory syncing for tests that need to exercise a
// failure after an on-disk rename. The default remains fsyncDir, so callers
// cannot weaken the transaction's durability unless they explicitly opt into
// this test seam.
func WithFsyncDir(syncDir func(string) error) Option {
	return func(o *options) {
		if syncDir != nil {
			o.syncDir = syncDir
		}
	}
}

type journal struct {
	Version    int                `json:"version"`
	ID         string             `json:"id"`
	Files      []journalFile      `json:"files"`
	Assertions []journalAssertion `json:"assertions,omitempty"`
	Reads      []ReadAssertion    `json:"reads,omitempty"`
	Place      *placeIntent       `json:"place,omitempty"`
	Register   *RegisterIntent    `json:"register,omitempty"`
}

type journalAssertion struct {
	Path      string                `json:"path"`
	Expected  Generation            `json:"expected"`
	Mode      fs.FileMode           `json:"mode"`
	Namespace *NamespaceExpectation `json:"namespace,omitempty"`
}

type journalFile struct {
	Path          string                `json:"path"`
	Temp          string                `json:"temp"`
	Old           Generation            `json:"old"`
	OldMode       fs.FileMode           `json:"old_mode"`
	OldLinkTarget string                `json:"old_link_target,omitempty"`
	NewDigest     string                `json:"new_digest"`
	NewMode       fs.FileMode           `json:"new_mode"`
	Delete        bool                  `json:"delete,omitempty"`
	Namespace     *NamespaceExpectation `json:"namespace,omitempty"`
}

type preparedFile struct {
	desired DesiredFile
	oldMode fs.FileMode
	temp    string
	// bound holds the captured layer destination for managed config/lock
	// paths, pinning the ancestor chain, honored link, and target identity
	// from the compare-and-swap check until publication.
	bound     *boundDestination
	namespace *boundNamespaceDestination
	// staging and tempName locate the staged file below the captured layer
	// directory for a bound destination.
	staging  *fsboundary.Dir
	tempName string
}

const (
	journalVersion               = 1
	maxDependencyFileSize  int64 = 4 << 20
	maxJournalSize               = maxDependencyFileSize
	maxRegisterJournalSize       = 10 << 20
)

func journalSizeLimit(j *journal) int64 {
	if j.Register != nil && j.Place == nil && len(j.Files)+len(j.Assertions)+len(j.Reads) == 0 {
		return maxRegisterJournalSize
	}
	return maxJournalSize
}

func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func ReadGeneration(path string) (Generation, error) {
	if ClassifyDestination(path) != AuthorityLegacy {
		_, generation, _, err := readManagedSnapshot(path)
		if err != nil {
			return Generation{}, fmt.Errorf("dependency transaction: read generation %s: %w", path, err)
		}
		return generation, nil
	}
	raw, _, err := readRegularFile(path, maxDependencyFileSize)
	if errors.Is(err, os.ErrNotExist) {
		return Generation{}, nil
	}
	if err != nil {
		return Generation{}, fmt.Errorf("dependency transaction: read generation %s: %w", path, err)
	}
	return Generation{Exists: true, Digest: Digest(raw)}, nil
}

// ReadGenerationAndMode reads the destination's content generation and
// permission bits from the same inspected file state. It is intended for
// callers that pass both pieces as a transaction precondition.
func ReadGenerationAndMode(path string) (Generation, fs.FileMode, error) {
	return inspectDestination(path)
}

// ReadSnapshot returns the destination bytes, content generation, and
// permission bits from one open file state, so a caller can both parse the
// current content and pass an exact compare-and-swap precondition for it.
// A missing destination returns zero values without error; symlinks,
// non-regular files, and oversize files are refused like other readers.
func ReadSnapshot(path string) ([]byte, Generation, fs.FileMode, error) {
	if ClassifyDestination(path) != AuthorityLegacy {
		raw, generation, mode, err := readManagedSnapshot(path)
		if err != nil {
			return nil, Generation{}, 0, fmt.Errorf("dependency transaction: snapshot %s: %w", path, err)
		}
		return raw, generation, mode, nil
	}
	raw, info, err := readRegularFile(path, maxDependencyFileSize)
	if errors.Is(err, os.ErrNotExist) {
		return nil, Generation{}, 0, nil
	}
	if err != nil {
		return nil, Generation{}, 0, fmt.Errorf("dependency transaction: snapshot %s: %w", path, err)
	}
	return raw, Generation{Exists: true, Digest: Digest(raw)}, info.Mode().Perm(), nil
}

func readRegularFile(path string, maxSize int64) ([]byte, fs.FileInfo, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, ErrUnsafePath
	}
	if maxSize > 0 && info.Size() > maxSize {
		return nil, nil, fmt.Errorf("%w: file exceeds %d bytes", ErrRecoveryBlocked, maxSize)
	}
	if err := unix.SetNonblock(fd, false); err != nil {
		return nil, nil, fmt.Errorf("restore blocking dependency reads %s: %w", path, err)
	}
	reader := io.Reader(file)
	if maxSize > 0 {
		reader = io.LimitReader(file, maxSize+1)
	}
	raw, err := io.ReadAll(reader)
	if err != nil {
		return nil, nil, err
	}
	if maxSize > 0 && int64(len(raw)) > maxSize {
		return nil, nil, fmt.Errorf("%w: file exceeds %d bytes", ErrRecoveryBlocked, maxSize)
	}
	return raw, info, nil
}

func Commit(ctx context.Context, stateDir string, desired []DesiredFile, opts ...Option) (Result, error) {
	cfg := applyOptions(opts)
	files, err := normalizeDesired(desired)
	if err != nil {
		return Result{}, err
	}
	if cfg.scope == nil && len(files) == 0 {
		return Result{}, ValidateReadAssertions(cfg.reads)
	}
	stateDir, err = prepareStateDir(stateDir)
	if err != nil {
		return Result{}, err
	}
	paths := desiredPaths(files)
	if cfg.scope != nil {
		seen := make(map[string]struct{}, len(paths)+len(cfg.reads))
		for _, path := range paths {
			seen[path] = struct{}{}
		}
		for _, read := range cfg.reads {
			if err := validateReadAssertion(read); err != nil {
				return Result{}, err
			}
			seen[read.Path] = struct{}{}
		}
		paths = paths[:0]
		for path := range seen {
			paths = append(paths, path)
		}
		sort.Strings(paths)
	}
	locks, err := acquireLocks(ctx, paths)
	if err != nil {
		return Result{}, err
	}
	defer releaseLocks(locks)
	if err := inject(cfg, FaultPoint{Stage: FaultAfterLocks, Index: -1}); err != nil {
		return Result{}, err
	}
	if cfg.scope == nil {
		return commitLocked(ctx, stateDir, files, cfg)
	}
	if err := checkPendingDestinations(stateDir, paths); err != nil {
		return Result{}, err
	}
	if err := ValidateReadAssertions(cfg.reads); err != nil {
		return Result{}, err
	}
	var publishMu sync.Mutex
	active := true
	closeScope := func() {
		publishMu.Lock()
		active = false
		publishMu.Unlock()
	}
	defer closeScope()
	called := false
	published := false
	var committedResult Result
	var publishErr error
	publish := func() (Result, error) {
		publishMu.Lock()
		defer publishMu.Unlock()
		if !active {
			return Result{}, ErrCommitScopeClosed
		}
		if called {
			publishErr = errors.New("dependency transaction: commit scope publish called more than once")
			return committedResult, publishErr
		}
		called = true
		result, err := commitLocked(ctx, stateDir, files, cfg)
		if err != nil {
			publishErr = err
			return result, err
		}
		published = true
		committedResult = result
		publishedMap := make(map[string]Generation, len(files))
		for _, file := range files {
			next := Generation{Exists: !file.Delete}
			if !file.Delete {
				next.Digest = Digest(file.Bytes)
			}
			publishedMap[file.Path] = next
		}
		postReads := append([]ReadAssertion(nil), cfg.reads...)
		for i := range postReads {
			if next, ok := publishedMap[postReads[i].Path]; ok {
				postReads[i].Expected = next
			}
		}
		for _, file := range files {
			postReads = append(postReads, ReadAssertion{Path: file.Path, RequestedPath: file.Path, Expected: publishedMap[file.Path]})
		}
		if err := ValidateReadAssertions(postReads); err != nil {
			publishErr = err
			return result, err
		}
		return result, nil
	}
	result, scopeErr := cfg.scope(ctx, publish)
	closeScope()
	if !called && scopeErr == nil {
		return Result{}, errors.New("dependency transaction: commit scope returned without publishing")
	}
	if publishErr != nil {
		if published {
			return committedResult, &CommittedScopeError{Err: publishErr}
		}
		return result, publishErr
	}
	if scopeErr != nil {
		if published {
			return committedResult, &CommittedScopeError{Err: scopeErr}
		}
		return result, scopeErr
	}
	return committedResult, nil
}

func commitLocked(ctx context.Context, stateDir string, files []DesiredFile, cfg options) (result Result, retErr error) {
	paths := desiredPaths(files)
	if err := checkPendingDestinations(stateDir, paths); err != nil {
		return Result{}, err
	}
	if err := ValidateReadAssertions(cfg.reads); err != nil {
		return Result{}, err
	}
	if err := rejectObjectAliases(files, cfg.reads); err != nil {
		return Result{}, err
	}
	changed := make([]preparedFile, 0, len(files))
	assertions := make([]journalAssertion, 0, len(files))
	var opened []*boundDestination
	var openedNamespaces []*boundNamespaceDestination
	defer func() {
		for _, bound := range opened {
			_ = bound.Close()
		}
		for _, bound := range openedNamespaces {
			if closeErr := bound.Close(); closeErr != nil {
				retErr = errors.Join(retErr, fmt.Errorf("close namespace destination: %w", closeErr))
			}
		}
	}()
	for _, file := range files {
		var bound *boundDestination
		var namespaceBound *boundNamespaceDestination
		var current Generation
		var mode fs.FileMode
		var err error
		if file.ExpectedLinkTarget != "" {
			snapshot, err := inspectLinkDestination(file.Path)
			if err != nil {
				return Result{}, err
			}
			if !snapshot.exists || !snapshot.symlink || snapshot.target != file.ExpectedLinkTarget {
				return Result{}, fmt.Errorf("%w: %s", ErrGenerationConflict, file.Path)
			}
			current = snapshot.generation
		} else if file.Namespace != nil {
			namespaceBound, err = bindNamespaceDestination(file.Path, file.Namespace)
			if err != nil {
				return Result{}, err
			}
			openedNamespaces = append(openedNamespaces, namespaceBound)
			current, mode, err = namespaceBound.inspect()
			if err != nil {
				return Result{}, err
			}
		} else if ClassifyDestination(file.Path) != AuthorityLegacy {
			bound, err = bindDestination(file.Path)
			if err != nil {
				return Result{}, err
			}
			opened = append(opened, bound)
			current, mode, err = bound.inspect()
			if err != nil {
				return Result{}, err
			}
		} else {
			current, mode, err = inspectDestination(file.Path)
			if err != nil {
				return Result{}, err
			}
		}
		if current != file.Expected || file.ExpectedMode != 0 && mode != file.ExpectedMode {
			return Result{}, fmt.Errorf("%w: %s", ErrGenerationConflict, file.Path)
		}
		if file.Delete && !current.Exists || !file.Delete && current.Exists && current.Digest == Digest(file.Bytes) && mode == file.Mode {
			assertions = append(assertions, journalAssertion{Path: file.Path, Expected: current, Mode: mode, Namespace: file.Namespace})
			continue
		}
		changed = append(changed, preparedFile{desired: file, oldMode: mode, bound: bound, namespace: namespaceBound})
	}
	if err := inject(cfg, FaultPoint{Stage: FaultAfterCAS, Index: -1}); err != nil {
		return Result{}, err
	}
	if err := validateNamespaceParticipants(files); err != nil {
		return Result{}, err
	}
	if len(changed) == 0 {
		return Result{}, nil
	}

	journalPublished := false
	// Deferred close runs before the unlink cleanup below only if it is
	// registered first: defers execute last-in-first-out, and Unlink needs
	// an open staging descriptor.
	defer func() {
		for _, file := range changed {
			if file.staging != nil {
				_ = file.staging.Close()
			}
		}
	}()
	defer func() {
		if !journalPublished {
			for _, file := range changed {
				if file.temp != "" {
					if file.staging != nil {
						_ = file.staging.Unlink(file.tempName)
					} else {
						_ = os.Remove(file.temp)
					}
				}
			}
		}
	}()
	stagedDirs := make(map[string]struct{}, len(changed))
	var stagedNamespaceDirs []*fsboundary.Dir
	for i := range changed {
		if !changed[i].desired.Delete {
			if changed[i].namespace != nil {
				temp, staging, name, err := stageNamespace(changed[i].namespace, changed[i].desired.Bytes, changed[i].desired.Mode)
				if err != nil {
					return Result{}, err
				}
				changed[i].temp = temp
				changed[i].staging = staging
				changed[i].tempName = name
				stagedNamespaceDirs = append(stagedNamespaceDirs, staging)
			} else if changed[i].bound != nil {
				temp, staging, name, err := stageManaged(changed[i].bound, changed[i].desired.Bytes, changed[i].desired.Mode)
				if err != nil {
					return Result{}, err
				}
				changed[i].temp = temp
				changed[i].staging = staging
				changed[i].tempName = name
				stagedDirs[filepath.Dir(temp)] = struct{}{}
			} else {
				temp, err := stageFile(changed[i].desired.Path, changed[i].desired.Bytes, changed[i].desired.Mode)
				if err != nil {
					return Result{}, err
				}
				changed[i].temp = temp
				stagedDirs[filepath.Dir(temp)] = struct{}{}
			}
		}
		if err := inject(cfg, FaultPoint{Stage: FaultAfterStage, Index: i, Path: changed[i].desired.Path}); err != nil {
			return Result{}, err
		}
		if err := validateNamespaceParticipants(files); err != nil {
			return Result{}, err
		}
	}
	for _, dir := range stagedNamespaceDirs {
		if err := dir.Sync(); err != nil {
			return Result{}, fmt.Errorf("dependency transaction: sync namespace staging directory: %w", err)
		}
	}
	for _, dir := range sortedKeys(stagedDirs) {
		if err := cfg.syncDir(dir); err != nil {
			return Result{}, err
		}
	}

	id, err := randomID()
	if err != nil {
		return Result{}, err
	}
	j := journal{Version: journalVersion, ID: id, Files: make([]journalFile, len(changed)), Assertions: assertions, Reads: cfg.reads}
	for i, file := range changed {
		j.Files[i] = journalFile{Path: file.desired.Path, Temp: file.temp, Old: file.desired.Expected, OldMode: file.oldMode, OldLinkTarget: file.desired.ExpectedLinkTarget, Delete: file.desired.Delete, NewMode: file.desired.Mode, Namespace: file.desired.Namespace}
		if !file.desired.Delete {
			j.Files[i].NewDigest = Digest(file.desired.Bytes)
		}
	}
	journalPath, err := persistJournal(stateDir, &j, cfg.syncDir)
	if journalPath != "" {
		// Rename publishes recovery evidence even when the following directory
		// fsync fails. Never remove staged files after that point.
		journalPublished = true
	}
	if err != nil {
		return Result{}, err
	}
	if err := inject(cfg, FaultPoint{Stage: FaultAfterJournal, Index: -1}); err != nil {
		return Result{}, err
	}
	for i, file := range j.Files {
		if err := inject(cfg, FaultPoint{Stage: FaultBeforePublish, Index: i, Path: file.Path}); err != nil {
			return Result{}, err
		}
		if err := validateJournalReads(j); err != nil {
			return Result{}, err
		}
		if err := validatePublishPreconditions(j.Files, j.Assertions, i); err != nil {
			return Result{}, err
		}
		if err := publishPrepared(changed[i], file, cfg.syncDir); err != nil {
			return Result{}, err
		}
		if err := inject(cfg, FaultPoint{Stage: FaultAfterPublish, Index: i, Path: file.Path}); err != nil {
			return Result{}, err
		}
	}
	if err := finalizeJournal(journalPath, stateDir, cfg.syncDir); err != nil {
		return Result{}, err
	}
	if err := inject(cfg, FaultPoint{Stage: FaultAfterFinalize, Index: -1}); err != nil {
		return Result{}, err
	}
	result = Result{Changed: make([]string, len(changed))}
	for i := range changed {
		result.Changed[i] = changed[i].desired.Path
	}
	slog.Info("dependency files committed", "files", len(result.Changed))
	return result, nil
}

func CheckPending(stateDir string) error {
	stateDir, err := normalizeDestinationPath(stateDir)
	if err != nil {
		return err
	}
	if err := validateDestinationAncestors(stateDir); err != nil {
		return err
	}
	entries, err := os.ReadDir(stateDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect dependency transaction journals: %w", err)
	}
	for _, entry := range entries {
		if isJournalEntry(entry) {
			path := filepath.Join(stateDir, entry.Name())
			if hasPlace, _ := journalHasPlace(path); hasPlace {
				journal, err := readJournal(path)
				if err != nil {
					return fmt.Errorf("%w: %s: %v", ErrRecoveryRequired, path, err)
				}
				if journal.Place != nil {
					pending, problem := placeJournalProblem(filepath.Dir(stateDir), path, journal.Place)
					if problem != nil {
						return fmt.Errorf("%w: %s: %s: %v", ErrRecoveryRequired, path, pending, problem)
					}
					return fmt.Errorf("%w: %s: %s", ErrRecoveryRequired, path, pending)
				}
			}
			return fmt.Errorf("%w: %s", ErrRecoveryRequired, path)
		}
	}
	return nil
}

// JournalFileReference names a destination and temporary path from a dependency journal.
type JournalFileReference struct {
	Path string `json:"path"`
	Temp string `json:"temp"`
}

// ReadJournalFileReferences reads file participants without decoding operation-specific journal payloads.
func ReadJournalFileReferences(path string) ([]JournalFileReference, error) {
	envelope, err := readJournalEnvelope(path)
	if err != nil {
		return nil, err
	}
	if len(envelope.Files) == 0 || string(envelope.Files) == "null" {
		return nil, nil
	}
	var files []JournalFileReference
	if err := json.Unmarshal(envelope.Files, &files); err != nil {
		return nil, err
	}
	return files, nil
}

type journalEnvelope struct {
	Place    json.RawMessage `json:"place"`
	Register json.RawMessage `json:"register"`
	Files    json.RawMessage `json:"files"`
}

func readJournalEnvelope(path string) (journalEnvelope, error) {
	var envelope journalEnvelope
	raw, _, err := readRegularFile(path, maxRegisterJournalSize)
	if err != nil {
		return envelope, err
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return envelope, err
	}
	hasPlace := len(envelope.Place) != 0 && string(envelope.Place) != "null"
	hasRegister := len(envelope.Register) != 0 && string(envelope.Register) != "null"
	if int64(len(raw)) > maxJournalSize && (hasPlace || !hasRegister) {
		return envelope, fmt.Errorf("%w: file exceeds %d bytes", ErrRecoveryBlocked, maxJournalSize)
	}
	return envelope, nil
}

func journalHasPlace(path string) (bool, error) {
	envelope, err := readJournalEnvelope(path)
	if err != nil {
		return false, err
	}
	return len(envelope.Place) != 0 && string(envelope.Place) != "null", nil
}

func isJournalEntry(entry os.DirEntry) bool {
	return !entry.IsDir() && strings.HasPrefix(entry.Name(), ".dependencytxn-") && strings.HasSuffix(entry.Name(), ".json")
}

func Recover(ctx context.Context, stateDir string, opts ...Option) error {
	cfg := applyOptions(opts)
	var err error
	stateDir, err = prepareStateDir(stateDir)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		return fmt.Errorf("dependency transaction: list journals: %w", err)
	}
	for _, entry := range entries {
		if !isJournalEntry(entry) {
			continue
		}
		if err := recoverJournal(ctx, filepath.Join(stateDir, entry.Name()), stateDir, cfg); err != nil {
			return err
		}
	}
	return nil
}

func readJournal(path string) (journal, error) {
	var j journal
	raw, _, err := readRegularFile(path, maxRegisterJournalSize)
	if err != nil {
		return j, fmt.Errorf("%w: read journal %s: %w", ErrRecoveryBlocked, path, err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&j); err != nil {
		return j, fmt.Errorf("%w: decode journal %s: %v", ErrRecoveryBlocked, path, err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return j, fmt.Errorf("%w: trailing data in journal %s", ErrRecoveryBlocked, path)
	}
	if int64(len(raw)) > journalSizeLimit(&j) {
		return j, fmt.Errorf("%w: journal %s exceeds its size limit", ErrRecoveryBlocked, path)
	}
	if err := validateJournalAt(&j, filepath.Dir(filepath.Dir(path))); err != nil {
		return j, fmt.Errorf("validate dependency journal %s: %w", path, err)
	}
	return j, nil
}

func checkPendingDestinations(stateDir string, paths []string) error {
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		return fmt.Errorf("inspect pending dependency destinations: %w", err)
	}
	for _, entry := range entries {
		if !isJournalEntry(entry) {
			continue
		}
		j, err := readJournal(filepath.Join(stateDir, entry.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if j.Place != nil {
			journalPath := filepath.Join(stateDir, entry.Name())
			pending, problem := placeJournalProblem(filepath.Dir(stateDir), journalPath, j.Place)
			if problem != nil {
				return fmt.Errorf("%w: %s: %s: %v", ErrRecoveryRequired, journalPath, pending, problem)
			}
			return fmt.Errorf("%w: %s: %s", ErrRecoveryRequired, journalPath, pending)
		}
		if j.Register != nil {
			for _, path := range paths {
				if path == j.Register.Ownership.Path {
					return fmt.Errorf("%w: %s", ErrRecoveryRequired, path)
				}
			}
			continue
		}
		pending := make(map[string]bool, len(j.Files)+len(j.Assertions)+len(j.Reads))
		for _, file := range j.Files {
			pending[file.Path] = true
		}
		for _, assertion := range j.Assertions {
			pending[assertion.Path] = true
		}
		for _, read := range j.Reads {
			pending[read.Path] = true
		}
		for _, path := range paths {
			if pending[path] {
				return fmt.Errorf("%w: %s", ErrRecoveryRequired, path)
			}
		}
	}
	return nil
}

func recoverJournal(ctx context.Context, path, stateDir string, cfg options) error {
	j, err := readJournal(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if j.Place != nil {
		return recoverPlaceJournal(ctx, path, stateDir, j, cfg)
	}
	if j.Register != nil {
		return recoverRegisterJournal(ctx, path, stateDir, j, cfg)
	}
	paths := make([]string, 0, len(j.Files)+len(j.Assertions))
	for i := range j.Files {
		paths = append(paths, j.Files[i].Path)
	}
	for i := range j.Assertions {
		paths = append(paths, j.Assertions[i].Path)
	}
	sort.Strings(paths)
	locks, err := acquireLocks(ctx, paths)
	if err != nil {
		return err
	}
	defer releaseLocks(locks)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("inspect locked recovery journal: %w", err)
	}
	if err := inject(cfg, FaultPoint{Stage: FaultAfterLocks, Index: -1}); err != nil {
		return err
	}
	if err := validateAssertions(j.Assertions); err != nil {
		return err
	}
	if err := validateJournalReads(j); err != nil {
		return err
	}

	seenOld := false
	for _, file := range j.Files {
		state, err := classify(file)
		if err != nil {
			return err
		}
		switch state {
		case "old":
			seenOld = true
		case "new":
			if seenOld {
				return fmt.Errorf("%w: transaction %s is not a published prefix", ErrRecoveryBlocked, j.ID)
			}
		default:
			return fmt.Errorf("%w: third-party bytes at %s", ErrRecoveryBlocked, file.Path)
		}
	}
	for i, file := range j.Files {
		state, _ := classify(file)
		if state == "new" {
			if file.Namespace != nil {
				bound, err := bindNamespaceDestination(file.Path, file.Namespace)
				if err != nil {
					return fmt.Errorf("%w: namespace changed while syncing %s: %w", ErrRecoveryBlocked, file.Path, err)
				}
				syncErr := bound.parent.Sync()
				closeErr := bound.Close()
				if err := errors.Join(syncErr, closeErr); err != nil {
					return err
				}
			} else if err := cfg.syncDir(filepath.Dir(file.Path)); err != nil {
				return err
			}
			continue
		}
		if err := inject(cfg, FaultPoint{Stage: FaultBeforePublish, Index: i, Path: file.Path}); err != nil {
			return err
		}
		if err := validateJournalReads(j); err != nil {
			return err
		}
		if err := validatePublishPreconditions(j.Files, j.Assertions, i); err != nil {
			return err
		}
		if err := publish(file, cfg.syncDir); err != nil {
			return err
		}
		if err := inject(cfg, FaultPoint{Stage: FaultAfterPublish, Index: i, Path: file.Path}); err != nil {
			return err
		}
	}
	if err := finalizeJournal(path, stateDir, cfg.syncDir); err != nil {
		return err
	}
	slog.Info("dependency transaction recovered", "journal", filepath.Base(path), "files", len(j.Files))
	return nil
}

func normalizeDesired(desired []DesiredFile) ([]DesiredFile, error) {
	files := append([]DesiredFile(nil), desired...)
	for i := range files {
		if files[i].Delete && (len(files[i].Bytes) != 0 || files[i].Mode != 0) {
			return nil, fmt.Errorf("%w: deletion cannot contain replacement bytes or mode: %s", ErrUnsafePath, files[i].Path)
		}
		if int64(len(files[i].Bytes)) > maxDependencyFileSize {
			return nil, fmt.Errorf("%w: desired file %s exceeds %d bytes", ErrRecoveryBlocked, files[i].Path, maxDependencyFileSize)
		}
		var path string
		var err error
		if files[i].ExpectedLinkTarget != "" {
			if files[i].Namespace != nil {
				return nil, fmt.Errorf("%w: namespace expectation cannot be combined with an expected link: %s", ErrUnsafePath, files[i].Path)
			}
			if !files[i].Expected.Exists || files[i].Expected.Digest != Digest([]byte(files[i].ExpectedLinkTarget)) || files[i].ExpectedMode != 0 || !files[i].Delete && files[i].Mode == 0 {
				return nil, fmt.Errorf("%w: invalid link participant: %s", ErrUnsafePath, files[i].Path)
			}
			path, err = normalizeDestinationPath(files[i].Path)
		} else if files[i].Namespace != nil {
			path, files[i].Namespace, err = normalizeNamespaceParticipant(files[i].Path, files[i].Namespace)
		} else {
			path, err = canonicalDestination(files[i].Path)
		}
		if err != nil {
			return nil, err
		}
		files[i].Path = path
		if err := validateGeneration(files[i].Expected); err != nil {
			return nil, fmt.Errorf("dependency transaction: expected generation for %s: %w", path, err)
		}
		if files[i].ExpectedMode != files[i].ExpectedMode.Perm() {
			return nil, fmt.Errorf("dependency transaction: invalid expected mode %o for %s", files[i].ExpectedMode, path)
		}
		if files[i].Mode != files[i].Mode.Perm() {
			return nil, fmt.Errorf("dependency transaction: invalid mode %o for %s", files[i].Mode, path)
		}
	}
	sort.Slice(files, func(i, k int) bool { return files[i].Path < files[k].Path })
	for i := 1; i < len(files); i++ {
		if files[i-1].Path == files[i].Path {
			return nil, fmt.Errorf("dependency transaction: duplicate destination %s", files[i].Path)
		}
	}
	return files, nil
}

func normalizeNamespaceParticipant(path string, namespace *NamespaceExpectation) (string, *NamespaceExpectation, error) {
	if namespace == nil {
		return "", nil, fmt.Errorf("%w: missing namespace expectation", ErrUnsafePath)
	}
	if err := validateCleanAbsolutePath(namespace.ScopePath); err != nil {
		return "", nil, err
	}
	if namespace.ScopeInode == 0 || namespace.ParentInode == 0 {
		return "", nil, fmt.Errorf("%w: namespace inode must be nonzero", ErrUnsafePath)
	}
	scopePath, err := normalizeDestinationPath(namespace.ScopePath)
	if err != nil {
		return "", nil, err
	}
	path, err = normalizeDestinationPath(path)
	if err != nil {
		return "", nil, err
	}
	copy := *namespace
	copy.ScopePath = scopePath
	if err := validateNamespaceExpectation(path, &copy); err != nil {
		return "", nil, err
	}
	return path, &copy, nil
}

func validateNamespaceExpectation(path string, namespace *NamespaceExpectation) error {
	if namespace == nil {
		return nil
	}
	if err := validateCleanAbsolutePath(path); err != nil {
		return err
	}
	if err := validateCleanAbsolutePath(namespace.ScopePath); err != nil {
		return err
	}
	if namespace.ScopeInode == 0 || namespace.ParentInode == 0 || ClassifyDestination(path) != AuthorityLegacy {
		return fmt.Errorf("%w: invalid legacy namespace expectation for %s", ErrUnsafePath, path)
	}
	rel, err := filepath.Rel(namespace.ScopePath, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("%w: namespace path %s escapes scope %s", ErrUnsafePath, path, namespace.ScopePath)
	}
	return nil
}

func validateNamespaceParticipants(files []DesiredFile) error {
	for _, file := range files {
		if file.Namespace == nil {
			continue
		}
		generation, mode, err := inspectNamespaceParticipant(file.Path, file.Namespace)
		if err != nil {
			return err
		}
		if generation != file.Expected || file.ExpectedMode != 0 && mode != file.ExpectedMode {
			return fmt.Errorf("%w: %s", ErrGenerationConflict, file.Path)
		}
	}
	return nil
}

// ValidateDestination validates the lexical destination used by a dependency
// transaction. Existing ancestors are inspected with Lstat so a symlink cannot
// be canonicalized into a different layer before the transaction starts.
// Managed config/lock destinations are validated by their layer authority
// instead: an approved link leaf stays named by its logical layer path and is
// captured through the descriptor boundary.
func ValidateDestination(path string) (string, error) {
	if ClassifyDestination(path) != AuthorityLegacy {
		return validateManagedDestinationPath(path)
	}
	path, err := normalizeDestinationPath(path)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err == nil && (info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular()) {
		return "", fmt.Errorf("%w: destination is not a regular file: %s", ErrUnsafePath, path)
	}
	if err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("dependency transaction: inspect destination %s: %w", path, err)
	}
	return path, nil
}

// CanonicalConfigDestination preserves the supported config-file symlink
// compatibility, but only when the target remains adjacent to the logical
// config path. It never follows an ancestor symlink, and therefore cannot
// redirect a config transaction (or its adjacent lock) outside its layer.
// Managed layer destinations keep their logical layer path: approved links
// are honored by the descriptor boundary at capture, read, and publication
// time instead of being resolved lexically here.
func CanonicalConfigDestination(path string) (string, error) {
	if ClassifyDestination(path) != AuthorityLegacy {
		return validateManagedDestinationPath(path)
	}
	path, err := normalizeDestinationPath(path)
	if err != nil {
		return "", err
	}
	parent := filepath.Dir(path)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return path, nil
	}
	if err != nil {
		return "", fmt.Errorf("dependency transaction: inspect config destination %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("%w: config destination is not a regular file: %s", ErrUnsafePath, path)
		}
		return path, nil
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("%w: resolve config destination symlink %s: %v", ErrUnsafePath, path, err)
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil || filepath.Dir(resolved) != parent {
		return "", fmt.Errorf("%w: config symlink target is outside its logical layer: %s", ErrUnsafePath, path)
	}
	resolvedInfo, err := os.Lstat(resolved)
	if err != nil {
		return "", fmt.Errorf("%w: inspect config symlink target %s: %v", ErrUnsafePath, resolved, err)
	}
	if !resolvedInfo.Mode().IsRegular() {
		return "", fmt.Errorf("%w: config symlink target is not a regular file: %s", ErrUnsafePath, resolved)
	}
	return resolved, nil
}

func canonicalDestination(path string) (string, error) {
	return ValidateDestination(path)
}

func normalizeDestinationPath(path string) (string, error) {
	if err := validateCleanAbsolutePath(path); err != nil {
		return "", err
	}
	// macOS exposes /var, /tmp, and /etc as root-level aliases into /private.
	// Resolve those platform aliases so ordinary temporary and system paths are
	// usable, while still rejecting every symlink below the trusted root alias.
	root := filepath.VolumeName(path) + string(filepath.Separator)
	relative := strings.TrimPrefix(path, root)
	first := relative
	if separator := strings.IndexByte(relative, byte(filepath.Separator)); separator >= 0 {
		first = relative[:separator]
	}
	if first != "" {
		alias := filepath.Join(root, first)
		info, err := os.Lstat(alias)
		if err != nil && !os.IsNotExist(err) {
			return "", fmt.Errorf("%w: inspect destination root %s: %v", ErrUnsafePath, alias, err)
		}
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			resolved, resolveErr := filepath.EvalSymlinks(alias)
			if resolveErr != nil {
				return "", fmt.Errorf("%w: resolve destination root alias %s: %v", ErrUnsafePath, alias, resolveErr)
			}
			expected := filepath.Join(string(filepath.Separator), "private", first)
			if resolved != expected || (first != "var" && first != "tmp" && first != "etc") {
				return "", fmt.Errorf("%w: symlink in destination ancestors: %s", ErrUnsafePath, alias)
			}
			path = filepath.Join(resolved, strings.TrimPrefix(path, alias))
		}
	}
	if err := validateDestinationAncestors(filepath.Dir(path)); err != nil {
		return "", err
	}
	return path, nil
}

func validateCleanAbsolutePath(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("%w: destination must be a clean absolute path: %s", ErrUnsafePath, path)
	}
	return nil
}

func validateDestinationAncestors(parent string) error {
	for current := parent; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: symlink in destination ancestors: %s", ErrUnsafePath, current)
			}
			if !info.IsDir() {
				return fmt.Errorf("%w: destination ancestor is not a directory: %s", ErrUnsafePath, current)
			}
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("%w: inspect destination ancestor %s: %v", ErrUnsafePath, current, err)
		}
		if filepath.Dir(current) == current {
			return nil
		}
	}
}

func prepareStateDir(path string) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", fmt.Errorf("%w: state directory must be a clean absolute path", ErrUnsafePath)
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return "", fmt.Errorf("dependency transaction: create state directory: %w", err)
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path {
		return "", fmt.Errorf("%w: state directory contains a symlink: %s", ErrUnsafePath, path)
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("%w: state path is not a directory: %s", ErrUnsafePath, path)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() {
		return "", fmt.Errorf("%w: state directory is not owned by the current user: %s", ErrUnsafePath, path)
	}
	if info.Mode().Perm() != 0o700 {
		if err := os.Chmod(path, 0o700); err != nil {
			return "", fmt.Errorf("dependency transaction: secure state directory: %w", err)
		}
	}
	return path, nil
}

func inspectDestination(path string) (Generation, fs.FileMode, error) {
	if ClassifyDestination(path) != AuthorityLegacy {
		return inspectManagedPath(path)
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return Generation{}, 0, nil
	}
	if err != nil {
		return Generation{}, 0, fmt.Errorf("dependency transaction: inspect %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return Generation{}, 0, fmt.Errorf("%w: destination is not regular: %s", ErrUnsafePath, path)
	}
	generation, err := ReadGeneration(path)
	return generation, info.Mode().Perm(), err
}

func stageFile(destination string, data []byte, mode fs.FileMode) (string, error) {
	file, err := os.CreateTemp(filepath.Dir(destination), ".dependencytxn-*.tmp")
	if err != nil {
		return "", fmt.Errorf("dependency transaction: create staged file: %w", err)
	}
	path := file.Name()
	ok := false
	defer func() {
		_ = file.Close()
		if !ok {
			_ = os.Remove(path)
		}
	}()
	if err := ensureContained(filepath.Dir(destination), path); err != nil {
		return "", err
	}
	if err := file.Chmod(mode); err != nil {
		return "", fmt.Errorf("dependency transaction: set staged mode: %w", err)
	}
	if _, err := file.Write(data); err != nil {
		return "", fmt.Errorf("dependency transaction: write staged file: %w", err)
	}
	if err := file.Sync(); err != nil {
		return "", fmt.Errorf("dependency transaction: sync staged file: %w", err)
	}
	if err := file.Close(); err != nil {
		return "", fmt.Errorf("dependency transaction: close staged file: %w", err)
	}
	ok = true
	return path, nil
}

func marshalBoundedJournal(j *journal, description string) ([]byte, error) {
	raw, err := json.Marshal(j)
	if err != nil {
		return nil, fmt.Errorf("dependency transaction: marshal journal: %w", err)
	}
	limit := journalSizeLimit(j)
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("%w: %s requires %d bytes; limit is %d", ErrRecoveryBlocked, description, len(raw), limit)
	}
	return raw, nil
}

func persistJournal(stateDir string, j *journal, syncDir func(string) error) (string, error) {
	raw, err := marshalBoundedJournal(j, "journal")
	if err != nil {
		return "", err
	}
	path := filepath.Join(stateDir, ".dependencytxn-"+j.ID+".json")
	temp, err := os.CreateTemp(stateDir, ".dependencytxn-journal-*.tmp")
	if err != nil {
		return "", fmt.Errorf("dependency transaction: create journal: %w", err)
	}
	tempPath := temp.Name()
	defer func() { _ = os.Remove(tempPath) }()
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return "", err
	}
	if _, err := temp.Write(raw); err != nil {
		_ = temp.Close()
		return "", err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return "", err
	}
	if err := temp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tempPath, path); err != nil {
		return "", fmt.Errorf("dependency transaction: publish journal: %w", err)
	}
	if err := syncDir(stateDir); err != nil {
		// The rename is already visible and the journal remains the durable
		// recovery authority even if its directory fsync failed.
		return path, err
	}
	return path, nil
}

func validatePublishPreconditions(files []journalFile, assertions []journalAssertion, publishIndex int) error {
	if err := validateAssertions(assertions); err != nil {
		return err
	}
	for i, file := range files {
		state, err := classify(file)
		if err != nil {
			return err
		}
		want := "old"
		if i < publishIndex {
			want = "new"
		}
		if state != want {
			return fmt.Errorf("%w: generation changed before publishing %s", ErrRecoveryBlocked, files[publishIndex].Path)
		}
	}
	return nil
}

func ValidateReadAssertions(reads []ReadAssertion) error {
	return validateReadAssertions(reads, nil)
}

func validateReadAssertions(reads []ReadAssertion, published map[string]Generation) error {
	for _, read := range reads {
		if err := validateReadAssertion(read); err != nil {
			return err
		}
		next, owned := published[read.Path]
		if !owned && ClassifyDestination(read.RequestedPath) != AuthorityLegacy {
			// The layer file was published through its managed path while
			// the loader recorded the read at the link's resolved target:
			// ownership follows the requested layer destination.
			if canonical, err := canonicalManagedPath(read.RequestedPath); err == nil {
				next, owned = published[canonical]
			}
		}
		if ClassifyDestination(read.Path) != AuthorityLegacy {
			// A managed read keeps its logical layer path; an approved link
			// resolves through the descriptor boundary, so the lexical
			// canonical comparison does not apply. The generation check
			// below reads through that boundary.
			generation, err := ReadGeneration(read.Path)
			if err != nil {
				return fmt.Errorf("%w: config read unavailable at %s: %w", ErrGenerationConflict, read.Path, err)
			}
			if generation != read.Expected && (!owned || generation != next) {
				return fmt.Errorf("%w: config read changed at %s", ErrGenerationConflict, read.Path)
			}
			continue
		}
		canonical, err := filepath.EvalSymlinks(read.RequestedPath)
		if errors.Is(err, os.ErrNotExist) && (!read.Expected.Exists || owned && !next.Exists) {
			canonical, err = CanonicalConfigDestination(read.RequestedPath)
		}
		if err != nil || canonical != read.Path {
			return fmt.Errorf("%w: config read path changed at %s", ErrGenerationConflict, read.RequestedPath)
		}
		generation, err := ReadGeneration(read.Path)
		if err != nil {
			return fmt.Errorf("%w: config read unavailable at %s: %w", ErrGenerationConflict, read.Path, err)
		}
		if generation != read.Expected && (!owned || generation != next) {
			return fmt.Errorf("%w: config read changed at %s", ErrGenerationConflict, read.Path)
		}
	}
	return nil
}

func validateReadAssertion(read ReadAssertion) error {
	if err := validateCleanAbsolutePath(read.Path); err != nil {
		return err
	}
	if err := validateCleanAbsolutePath(read.RequestedPath); err != nil {
		return err
	}
	return validateGeneration(read.Expected)
}

func validateJournalReads(j journal) error {
	if len(j.Reads) == 0 {
		return nil
	}
	published := make(map[string]Generation, len(j.Files))
	for _, file := range j.Files {
		published[file.Path] = Generation{Exists: !file.Delete, Digest: file.NewDigest}
	}
	if err := validateReadAssertions(j.Reads, published); err != nil {
		return fmt.Errorf("%w: %w", ErrRecoveryBlocked, err)
	}
	return nil
}

func validateAssertions(assertions []journalAssertion) error {
	for _, assertion := range assertions {
		var generation Generation
		var mode fs.FileMode
		var err error
		if assertion.Namespace != nil {
			if err := validateNamespaceExpectation(assertion.Path, assertion.Namespace); err != nil {
				return fmt.Errorf("%w: invalid namespace assertion: %w", ErrRecoveryBlocked, err)
			}
			generation, mode, err = inspectNamespaceParticipant(assertion.Path, assertion.Namespace)
			if err != nil {
				return fmt.Errorf("%w: namespace assertion unavailable at %s: %w", ErrRecoveryBlocked, assertion.Path, err)
			}
		} else {
			generation, mode, err = inspectDestination(assertion.Path)
			if err != nil {
				return err
			}
		}
		if generation != assertion.Expected || mode != assertion.Mode {
			return fmt.Errorf("%w: asserted generation changed at %s", ErrRecoveryBlocked, assertion.Path)
		}
	}
	return nil
}

// publishPrepared publishes one journaled file during a live commit. Bound
// destinations rename or unlink descriptor-relatively through the captured
// layer boundary; legacy destinations keep the path-based behavior.
func publishPrepared(prepared preparedFile, file journalFile, syncDir func(string) error) error {
	if prepared.namespace != nil {
		if err := prepared.namespace.verifyNamespace(); err != nil {
			return err
		}
		if file.Delete {
			if err := prepared.namespace.dest.RemoveLeaf(); err != nil {
				return mapBoundaryErr(err)
			}
			return nil
		}
		if filepath.Base(file.Temp) != prepared.tempName {
			return fmt.Errorf("%w: namespace staged name changed for %s", ErrRecoveryBlocked, file.Path)
		}
		if err := validateNamespaceStaged(prepared.namespace, file); err != nil {
			return err
		}
		if err := prepared.namespace.verifyNamespace(); err != nil {
			return err
		}
		if err := prepared.namespace.dest.Publish(prepared.staging, prepared.tempName); err != nil {
			return mapBoundaryErr(err)
		}
		return nil
	}
	if prepared.bound == nil {
		return publish(file, syncDir)
	}
	if file.Delete {
		if err := prepared.bound.dest.RemoveLeaf(); err != nil {
			return mapBoundaryErr(err)
		}
		return nil
	}
	if err := validateStaged(file); err != nil {
		return err
	}
	if err := prepared.bound.dest.Publish(prepared.staging, prepared.tempName); err != nil {
		return mapBoundaryErr(err)
	}
	return nil
}

func publish(file journalFile, syncDir func(string) error) error {
	if file.Namespace != nil {
		return publishNamespaceJournal(file)
	}
	if ClassifyDestination(file.Path) != AuthorityLegacy {
		// Recovery rebinds the managed destination from its journaled path
		// and publishes through a fresh capture of the layer boundary.
		return publishManagedJournal(file, syncDir)
	}
	state, err := classify(file)
	if err != nil {
		return err
	}
	if state == "new" {
		return nil
	}
	if state != "old" {
		return fmt.Errorf("%w: third-party bytes at %s", ErrRecoveryBlocked, file.Path)
	}
	if file.Delete {
		if file.OldLinkTarget != "" {
			if err := unlinkSymlinkAt(file.Path, file.OldLinkTarget); err != nil {
				return err
			}
		} else if err := os.Remove(file.Path); err != nil {
			return fmt.Errorf("dependency transaction: delete %s: %w", file.Path, err)
		}
	} else if file.OldLinkTarget != "" {
		if err := replaceSymlinkAt(file); err != nil {
			return err
		}
	} else {
		if err := validateStaged(file); err != nil {
			return err
		}
		if err := os.Rename(file.Temp, file.Path); err != nil {
			return fmt.Errorf("dependency transaction: publish %s: %w", file.Path, err)
		}
	}
	return syncDir(filepath.Dir(file.Path))
}

func publishNamespaceJournal(file journalFile) (retErr error) {
	state, err := classify(file)
	if err != nil {
		return err
	}
	if state == "new" {
		return nil
	}
	if state != "old" {
		return fmt.Errorf("%w: third-party bytes at %s", ErrRecoveryBlocked, file.Path)
	}
	bound, err := bindNamespaceDestination(file.Path, file.Namespace)
	if err != nil {
		return fmt.Errorf("%w: namespace rebind refused at %s: %w", ErrRecoveryBlocked, file.Path, err)
	}
	defer func() { retErr = errors.Join(retErr, bound.Close()) }()
	if err := bound.verifyNamespace(); err != nil {
		return fmt.Errorf("%w: namespace changed before recovery publication at %s: %w", ErrRecoveryBlocked, file.Path, err)
	}
	if file.Delete {
		return mapBoundaryErr(bound.dest.RemoveLeaf())
	}
	if err := validateNamespaceStaged(bound, file); err != nil {
		return err
	}
	staging, err := bound.dest.StagingDir()
	if err != nil {
		return mapBoundaryErr(err)
	}
	defer func() { retErr = errors.Join(retErr, staging.Close()) }()
	if err := bound.dest.Publish(staging, filepath.Base(file.Temp)); err != nil {
		return mapBoundaryErr(err)
	}
	return nil
}

func classify(file journalFile) (state string, retErr error) {
	if file.Namespace != nil {
		if file.OldLinkTarget != "" {
			return "", fmt.Errorf("%w: namespace participant has a link expectation", ErrRecoveryBlocked)
		}
		if err := validateNamespaceExpectation(file.Path, file.Namespace); err != nil {
			return "", fmt.Errorf("%w: invalid journal namespace: %w", ErrRecoveryBlocked, err)
		}
		bound, err := bindNamespaceDestination(file.Path, file.Namespace)
		if err != nil {
			return "", fmt.Errorf("%w: namespace changed at %s: %w", ErrRecoveryBlocked, file.Path, err)
		}
		defer func() { retErr = errors.Join(retErr, bound.Close()) }()
		generation, mode, err := bound.inspect()
		if err != nil {
			return "", fmt.Errorf("%w: inspect namespace destination %s: %w", ErrRecoveryBlocked, file.Path, err)
		}
		if generation == file.Old && (!generation.Exists || mode == file.OldMode) {
			return "old", nil
		}
		if generation == (Generation{Exists: !file.Delete, Digest: file.NewDigest}) && mode == file.NewMode {
			return "new", nil
		}
		return "foreign", nil
	}
	if file.OldLinkTarget != "" {
		parent, name, err := openParentNoFollow(file.Path)
		if err != nil {
			if !file.Delete {
				return "", fmt.Errorf("%w: replacement path is unsafe: %w", ErrRecoveryBlocked, err)
			}
			return "", err
		}
		defer func() { _ = unix.Close(parent) }()
		snapshot, err := inspectLinkAt(parent, name)
		if err != nil {
			return "", err
		}
		if !snapshot.exists {
			if file.Delete {
				return "new", nil
			}
			return "foreign", nil
		}
		if snapshot.symlink && snapshot.target == file.OldLinkTarget && snapshot.generation == file.Old {
			return "old", nil
		}
		if file.Delete || snapshot.stat.Mode&unix.S_IFMT != unix.S_IFREG {
			return "foreign", nil
		}
		if filepath.Clean(filepath.Dir(file.Temp)) != filepath.Clean(filepath.Dir(file.Path)) {
			return "", fmt.Errorf("%w: replacement stage is not beside %s", ErrRecoveryBlocked, file.Path)
		}
		stageName := filepath.Base(file.Temp)
		var stageInfo unix.Stat_t
		if err := unix.Fstatat(parent, stageName, &stageInfo, unix.AT_SYMLINK_NOFOLLOW); err == nil {
			return "foreign", nil
		} else if !errors.Is(err, unix.ENOENT) {
			return "", fmt.Errorf("%w: inspect replacement stage for %s: %v", ErrRecoveryBlocked, file.Path, err)
		}
		fd, data, current, err := readRegularFileAt(parent, name)
		if err != nil {
			return "", err
		}
		_ = unix.Close(fd)
		if snapshot.stat.Dev != current.Dev || snapshot.stat.Ino != current.Ino || current.Nlink != 1 ||
			uint32(current.Mode)&0o7777 != uint32(file.NewMode) || Digest(data) != file.NewDigest {
			return "foreign", nil
		}
		return "new", nil
	}
	generation, mode, err := inspectDestination(file.Path)
	if err != nil {
		return "", err
	}
	if generation == file.Old && (!generation.Exists || mode == file.OldMode) {
		return "old", nil
	}
	if generation == (Generation{Exists: !file.Delete, Digest: file.NewDigest}) && mode == file.NewMode {
		return "new", nil
	}
	return "foreign", nil
}

func validateStaged(file journalFile) error {
	if err := validateStagingPath(file); err != nil {
		return err
	}
	raw, info, err := readRegularFile(file.Temp, maxDependencyFileSize)
	if err != nil {
		return fmt.Errorf("%w: staged file unavailable for %s", ErrRecoveryBlocked, file.Path)
	}
	if Digest(raw) != file.NewDigest || info.Mode().Perm() != file.NewMode {
		return fmt.Errorf("%w: staged file changed for %s", ErrRecoveryBlocked, file.Path)
	}
	return nil
}

func validateJournal(j *journal) error {
	return validateJournalAt(j, "")
}

func validateJournalAt(j *journal, stateRoot string) error {
	for _, read := range j.Reads {
		if err := validateReadAssertion(read); err != nil {
			return fmt.Errorf("%w: invalid read assertion: %w", ErrRecoveryBlocked, err)
		}
	}
	if j.Version != journalVersion || j.ID == "" {
		return fmt.Errorf("%w: invalid journal header", ErrRecoveryBlocked)
	}
	if j.Place != nil && j.Register != nil {
		return fmt.Errorf("%w: journal mixes place and register intents", ErrRecoveryBlocked)
	}
	if j.Place != nil {
		if len(j.Files) != 0 || len(j.Assertions) != 0 || len(j.Reads) != 0 {
			return fmt.Errorf("%w: place journal mixes transaction intents", ErrRecoveryBlocked)
		}
		return validatePlaceJournal(j, stateRoot)
	}
	if j.Register != nil {
		if len(j.Files) != 0 || len(j.Assertions) != 0 || len(j.Reads) != 0 {
			return fmt.Errorf("%w: register journal mixes transaction intents", ErrRecoveryBlocked)
		}
		return validateRegisterIntent(j.Register, stateRoot)
	}
	if len(j.Files) == 0 {
		return fmt.Errorf("%w: invalid journal header", ErrRecoveryBlocked)
	}
	destinations := make(map[string]struct{}, len(j.Files)+len(j.Assertions))
	previous := ""
	for _, file := range j.Files {
		canonical := ""
		var err error
		if file.OldLinkTarget != "" {
			canonical, err = normalizeDestinationPath(file.Path)
		} else {
			canonical, err = canonicalDestination(file.Path)
		}
		if err != nil || canonical != file.Path || file.Path <= previous {
			return fmt.Errorf("%w: unsafe or unordered journal destination %s", ErrRecoveryBlocked, file.Path)
		}
		if file.Namespace != nil {
			if file.OldLinkTarget != "" {
				return fmt.Errorf("%w: namespace participant carries a link target", ErrRecoveryBlocked)
			}
			if err := validateNamespaceExpectation(file.Path, file.Namespace); err != nil {
				return fmt.Errorf("%w: invalid journal namespace: %w", ErrRecoveryBlocked, err)
			}
		}
		if err := validateGeneration(file.Old); err != nil {
			return fmt.Errorf("%w: invalid journal digest for %s", ErrRecoveryBlocked, file.Path)
		}
		if err := validateGeneration(Generation{Exists: !file.Delete, Digest: file.NewDigest}); err != nil {
			return fmt.Errorf("%w: invalid journal digest for %s", ErrRecoveryBlocked, file.Path)
		}
		if file.NewMode != file.NewMode.Perm() || file.OldMode != file.OldMode.Perm() {
			return fmt.Errorf("%w: invalid journal mode for %s", ErrRecoveryBlocked, file.Path)
		}
		if file.OldLinkTarget != "" {
			if !file.Old.Exists || file.Old.Digest != Digest([]byte(file.OldLinkTarget)) || file.OldMode != 0 {
				return fmt.Errorf("%w: invalid link generation for %s", ErrRecoveryBlocked, file.Path)
			}
			if file.Delete {
				if file.Temp != "" || file.NewDigest != "" || file.NewMode != 0 {
					return fmt.Errorf("%w: invalid link deletion for %s", ErrRecoveryBlocked, file.Path)
				}
			} else {
				if file.Temp == "" || file.NewDigest == "" || file.NewMode == 0 ||
					filepath.Dir(file.Temp) != filepath.Dir(file.Path) {
					return fmt.Errorf("%w: invalid link replacement for %s", ErrRecoveryBlocked, file.Path)
				}
				if err := ensureContained(filepath.Dir(file.Path), file.Temp); err != nil {
					return fmt.Errorf("%w: %v", ErrRecoveryBlocked, err)
				}
			}
		} else if file.Delete {
			if !file.Old.Exists || file.Temp != "" || file.NewMode != 0 {
				return fmt.Errorf("%w: invalid journal deletion for %s", ErrRecoveryBlocked, file.Path)
			}
		} else if err := validateStagingPath(file); err != nil {
			return fmt.Errorf("%w: %w", ErrRecoveryBlocked, err)
		}
		destinations[file.Path] = struct{}{}
		previous = file.Path
	}
	previous = ""
	for _, assertion := range j.Assertions {
		canonical, err := canonicalDestination(assertion.Path)
		_, duplicate := destinations[assertion.Path]
		if err != nil || canonical != assertion.Path || assertion.Path <= previous || duplicate {
			return fmt.Errorf("%w: unsafe, duplicate, or unordered journal assertion %s", ErrRecoveryBlocked, assertion.Path)
		}
		if assertion.Namespace != nil {
			if err := validateNamespaceExpectation(assertion.Path, assertion.Namespace); err != nil {
				return fmt.Errorf("%w: invalid journal assertion namespace: %w", ErrRecoveryBlocked, err)
			}
		}
		if err := validateGeneration(assertion.Expected); err != nil || !assertion.Expected.Exists && assertion.Mode != 0 || assertion.Mode != assertion.Mode.Perm() {
			return fmt.Errorf("%w: invalid journal assertion for %s", ErrRecoveryBlocked, assertion.Path)
		}
		destinations[assertion.Path] = struct{}{}
		previous = assertion.Path
	}
	return nil
}

func validateGeneration(g Generation) error {
	if g.Exists != (g.Digest != "") || g.Exists && !validDigest(g.Digest) {
		return errors.New("existence and SHA-256 digest disagree")
	}
	return nil
}

func validDigest(digest string) bool {
	if len(digest) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil && strings.ToLower(digest) == digest
}

func ensureContained(dir, path string) error {
	rel, err := filepath.Rel(dir, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("%w: path %s escapes %s", ErrUnsafePath, path, dir)
	}
	return nil
}

func finalizeJournal(path, stateDir string, syncDir func(string) error) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("dependency transaction: remove journal: %w", err)
	}
	return syncDir(stateDir)
}

func fsyncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("dependency transaction: open directory for sync: %w", err)
	}
	if err := dir.Sync(); err != nil {
		_ = dir.Close()
		return fmt.Errorf("dependency transaction: sync directory: %w", err)
	}
	if err := dir.Close(); err != nil {
		return fmt.Errorf("dependency transaction: close directory after sync: %w", err)
	}
	return nil
}

func desiredPaths(files []DesiredFile) []string {
	paths := make([]string, len(files))
	for i := range files {
		paths[i] = files[i].Path
	}
	return paths
}

func randomID() (string, error) {
	var id [16]byte
	if _, err := io.ReadFull(rand.Reader, id[:]); err != nil {
		return "", fmt.Errorf("dependency transaction: generate journal ID: %w", err)
	}
	return hex.EncodeToString(id[:]), nil
}

func sortedKeys(values map[string]struct{}) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func applyOptions(opts []Option) options {
	cfg := options{syncDir: fsyncDir, syncPruneParent: (*fsboundary.Dir).Sync, fault: defaultFault}
	for _, opt := range opts {
		opt(&cfg)
	}
	return cfg
}

func inject(cfg options, point FaultPoint) error {
	if cfg.fault == nil {
		return nil
	}
	return cfg.fault(point)
}
