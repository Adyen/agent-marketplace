package pipeline

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/materialize"
)

const (
	convergenceMagic   = "AMC1"
	convergenceVersion = uint32(1)
	maxConvergenceSize = 16 << 20 // 16 MiB safety cap
)

// ConvergenceWatch records the exact filesystem identity of a single path
// (file, symlink, directory, or expected-absent path) validated by the
// convergence fast path.
type ConvergenceWatch struct {
	Path     string
	Exists   bool
	Identity fsboundary.Identity
}

// ConvergenceGitRef records one locked Git source tracked by a converged sync
// so `update` can check upstream refs directly before doing any full work.
type ConvergenceGitRef struct {
	CanonicalURL string
	FetchURL     string
	Ref          string
	CommitHex    string
	Algorithm    string
	Scope        string
}

// ConvergenceStamp captures the complete input and output filesystem state of a
// clean, error-free, warning-free `sync` for a workspace. Any modification to
// configs, includes, locks, exact-Git snapshot roots, compiled link caches,
// manifests, ownership state, output directories, environment variables, or the
// binary itself invalidates the stamp and falls back to the full pipeline.
type ConvergenceStamp struct {
	Version             string
	ExePath             string
	ExeIdentity         fsboundary.Identity
	EnvHash             [32]byte
	DepTxnDir           string
	HasMachineBackup    bool
	GlobalConfigEnsured bool
	RegistryCount       int
	ResolvedCount       int
	LockedGitRefs       []ConvergenceGitRef
	Watches             []ConvergenceWatch
}

// ConvergenceSaveInput carries the data from a completed clean sync needed to
// record a convergence stamp.
type ConvergenceSaveInput struct {
	Workspace           Workspace
	Version             string
	DepTxnDir           string
	GlobalConfigEnsured bool
	PreState            []ConvergenceWatch
	SyncResult          SyncResult
	LockMetadata        []LockMetadata
}

// ConvergenceCheckOptions selects which checks apply for a fast-path hit.
type ConvergenceCheckOptions struct {
	Workspace           Workspace
	Version             string
	DepTxnDir           string
	RequireGlobalConfig bool
	AllowMachineBackup  bool
}

func convergenceStampPath(ws Workspace) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("resolve user home directory")
	}
	key := sha256.Sum256([]byte(ws.RepoRoot() + "\x00" + ws.LocalConfigDir() + "\x00" + os.Getenv("XDG_CACHE_HOME") + "\x00" + os.Getenv("XDG_STATE_HOME")))
	dir := filepath.Join(home, ".agent-marketplace", "convergence")
	return filepath.Join(dir, hex.EncodeToString(key[:])+".bin"), nil
}

func checkPrivateOwner(info fs.FileInfo) bool {
	if runtime.GOOS == "windows" {
		return true
	}
	id, err := fsboundary.FileInfoIdentity(info)
	if err != nil {
		return false
	}
	euid := os.Geteuid()
	return euid >= 0 && uint64(euid) == uint64(id.UID)
}

func verifyPrivateConvergenceDir(dir string) bool {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	if info.Mode().Perm() != 0o700 {
		return false
	}
	return checkPrivateOwner(info)
}

func readPrivateConvergenceFile(path string) ([]byte, bool) {
	if !verifyPrivateConvergenceDir(filepath.Dir(path)) {
		return nil, false
	}
	linfo, err := os.Lstat(path)
	if err != nil || !linfo.Mode().IsRegular() {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxConvergenceSize {
		return nil, false
	}
	if info.Mode().Perm() != 0o600 || !checkPrivateOwner(info) {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxConvergenceSize+1))
	if err != nil || len(raw) == 0 || len(raw) > maxConvergenceSize {
		return nil, false
	}
	return raw, true
}

// CaptureConvergencePreState snapshots the workspace's primary config, lock,
// and coordination paths before a sync or update runs so SaveSyncConvergence
// refuses to persist a stamp if any input changed concurrently during execution.
func CaptureConvergencePreState(ws Workspace) []ConvergenceWatch {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	repoRoot := ws.RepoRoot()
	localDir := ws.LocalConfigDir()
	var paths []string
	addLock := func(cfgPath string) {
		if cfgPath == "" {
			return
		}
		paths = append(paths, cfgPath)
		if lp, lErr := lockfile.PathForConfig(cfgPath); lErr == nil {
			paths = append(paths, lp)
		}
	}
	addLock(config.OrganizationConfigPath())
	addLock(filepath.Join(homeDir, ".agents", "config.yaml"))
	addLock(config.ProjectConfigPath(repoRoot))
	addLock(filepath.Join(localDir, ".agents", "config.local.yaml"))
	paths = append(paths, filepath.Join(localDir, ".gitignore"))
	watches := make([]ConvergenceWatch, 0, len(paths))
	for _, p := range paths {
		if w, ok := statWatch(p); ok {
			watches = append(watches, w)
		}
	}
	return watches
}

func currentBinaryFingerprint() (string, fsboundary.Identity, bool) {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return "", fsboundary.Identity{}, false
	}
	info, err := os.Stat(exe)
	if err != nil {
		return "", fsboundary.Identity{}, false
	}
	id, err := fsboundary.FileInfoIdentity(info)
	if err != nil {
		return "", fsboundary.Identity{}, false
	}
	return exe, id, true
}

func currentEnvFingerprint() [32]byte {
	keys := []string{
		"HOME",
		"XDG_CACHE_HOME",
		"XDG_STATE_HOME",
		"XDG_CONFIG_HOME",
		"CODEX_HOME",
		"CLAUDE_CONFIG_DIR",
		"OPENCODE_CONFIG",
		"OPENCODE_CONFIG_DIR",
		"GIT_DIR",
		"GIT_COMMON_DIR",
		"GIT_WORK_TREE",
		"GIT_CEILING_DIRECTORIES",
		"GIT_CONFIG_SYSTEM",
		"GIT_CONFIG_NOSYSTEM",
		"GIT_ASKPASS",
	}
	var pairs []string
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok {
			pairs = append(pairs, k+"="+v)
		}
	}
	for _, entry := range os.Environ() {
		k, _, ok := strings.Cut(entry, "=")
		if !ok || !strings.HasPrefix(k, "AGENT_MARKETPLACE_") {
			continue
		}
		// Logging settings do not affect config/lock/materialized output.
		switch k {
		case "AGENT_MARKETPLACE_LOG_ENABLED", "AGENT_MARKETPLACE_LOG_LEVEL", "AGENT_MARKETPLACE_LOG_FILE":
			continue
		}
		pairs = append(pairs, entry)
	}
	sort.Strings(pairs)
	h := sha256.New()
	for _, p := range pairs {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

func depTxnDirClean(dir string) bool {
	if dir == "" {
		return false
	}
	return dependencytxn.CheckPending(dir) == nil
}

func statWatch(path string) (ConvergenceWatch, bool) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ConvergenceWatch{Path: path, Exists: false}, true
	}
	if err != nil {
		return ConvergenceWatch{}, false
	}
	id, err := fsboundary.FileInfoIdentity(info)
	if err != nil {
		return ConvergenceWatch{}, false
	}
	return ConvergenceWatch{Path: path, Exists: true, Identity: id}, true
}

func verifyWatch(w ConvergenceWatch) bool {
	info, err := os.Lstat(w.Path)
	if !w.Exists {
		return errors.Is(err, fs.ErrNotExist)
	}
	if err != nil {
		return false
	}
	id, err := fsboundary.FileInfoIdentity(info)
	if err != nil {
		return false
	}
	return id.SameState(w.Identity)
}

// CheckSyncConvergence verifies the workspace's saved convergence stamp.
// Returns (stamp, true) only when the binary, environment, pending transaction
// state, and every watched config, lock, snapshot, cache, and output entry match
// their recorded filesystem state.
func CheckSyncConvergence(opts ConvergenceCheckOptions) (*ConvergenceStamp, bool) {
	if os.Getenv("AGENT_MARKETPLACE_E2E_CRASH_AT") != "" {
		return nil, false
	}
	stampPath, err := convergenceStampPath(opts.Workspace)
	if err != nil {
		return nil, false
	}
	raw, ok := readPrivateConvergenceFile(stampPath)
	if !ok {
		return nil, false
	}
	stamp, ok := decodeConvergenceStamp(raw)
	if !ok {
		return nil, false
	}
	if stamp.Version != opts.Version {
		return nil, false
	}
	if opts.RequireGlobalConfig && !stamp.GlobalConfigEnsured {
		return nil, false
	}
	if stamp.HasMachineBackup && !opts.AllowMachineBackup {
		return nil, false
	}
	exe, exeID, ok := currentBinaryFingerprint()
	if !ok || exe != stamp.ExePath || !exeID.SameState(stamp.ExeIdentity) {
		return nil, false
	}
	if currentEnvFingerprint() != stamp.EnvHash {
		return nil, false
	}
	if opts.DepTxnDir != "" && opts.DepTxnDir != stamp.DepTxnDir {
		return nil, false
	}
	if !depTxnDirClean(stamp.DepTxnDir) {
		return nil, false
	}
	if !verifyWatches(stamp.Watches) {
		return nil, false
	}
	slog.Debug("sync convergence stamp hit", "watches", len(stamp.Watches), "resolved", stamp.ResolvedCount)
	return stamp, true
}

// CheckUpdateConvergence verifies the saved convergence stamp AND confirms that
// every locked Git ref still resolves to its exact locked commit OID.
func CheckUpdateConvergence(ctx context.Context, opts ConvergenceCheckOptions, selectedScopes map[lockfile.Scope]bool) (*ConvergenceStamp, bool) {
	stamp, ok := CheckSyncConvergence(opts)
	if !ok || len(stamp.LockedGitRefs) == 0 {
		return nil, false
	}
	// If the caller narrowed scopes, ensure every locked Git ref in the stamp
	// belongs to a selected scope (or unselected scopes are unchanged either way,
	// since we only skip when ALL refs are unchanged!).
	_ = selectedScopes

	refs := stamp.LockedGitRefs
	if len(refs) == 1 {
		if !cache.RemoteRefMatchesCommitOID(ctx, refs[0].FetchURL, refs[0].Ref, refs[0].CommitHex) {
			return nil, false
		}
		return stamp, true
	}
	workers := min(max(runtime.GOMAXPROCS(0), 1), len(refs), 8)
	var mismatch atomic.Bool
	var next atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				if mismatch.Load() || ctx.Err() != nil {
					return
				}
				i := int(next.Add(1) - 1)
				if i >= len(refs) {
					return
				}
				r := refs[i]
				if !cache.RemoteRefMatchesCommitOID(ctx, r.FetchURL, r.Ref, r.CommitHex) {
					mismatch.Store(true)
					return
				}
			}
		})
	}
	wg.Wait()
	if mismatch.Load() || ctx.Err() != nil {
		return nil, false
	}
	slog.Debug("update convergence stamp hit", "refs", len(refs), "watches", len(stamp.Watches))
	return stamp, true
}

func verifyWatches(watches []ConvergenceWatch) bool {
	if len(watches) == 0 {
		return false
	}
	if len(watches) <= 32 {
		for _, w := range watches {
			if !verifyWatch(w) {
				return false
			}
		}
		return true
	}
	workers := min(max(runtime.GOMAXPROCS(0), 1), 8)
	var failed atomic.Bool
	var next atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				if failed.Load() {
					return
				}
				i := int(next.Add(1) - 1)
				if i >= len(watches) {
					return
				}
				if !verifyWatch(watches[i]) {
					failed.Store(true)
					return
				}
			}
		})
	}
	wg.Wait()
	return !failed.Load()
}

// SaveSyncConvergence writes a convergence stamp after a clean, error-free,
// warning-free sync. Any eligibility mismatch or I/O error is silently ignored
// (best-effort acceleration cache; never fails a command).
func SaveSyncConvergence(input ConvergenceSaveInput) {
	sr := input.SyncResult
	if len(sr.Errors) > 0 || len(sr.Warnings) > 0 || sr.CatalogLoad.MalformedCount > 0 {
		return
	}
	if len(sr.PluginDeliveries) > 0 || len(sr.Resolved) == 0 || sr.MergedCfg == nil {
		return
	}
	if sr.Report == nil || len(sr.Report.HookChanges) > 0 || len(sr.Report.RetainedPluginData) > 0 {
		return
	}
	// Require Git-only exact-locked sources (no live local directories, no
	// Marketplace endpoints which may carry dynamic online revocation state).
	if len(sr.MergedCfg.Marketplaces) > 0 || len(sr.MergedCfg.Registries) == 0 {
		return
	}
	for _, reg := range sr.MergedCfg.Registries {
		if reg.IsLocal() || reg.Format != "" {
			return
		}
	}
	exe, exeID, ok := currentBinaryFingerprint()
	if !ok {
		return
	}
	stampPath, err := convergenceStampPath(input.Workspace)
	if err != nil {
		return
	}

	homeDir, err := os.UserHomeDir()
	if err != nil {
		return
	}
	repoRoot := input.Workspace.RepoRoot()
	localDir := input.Workspace.LocalConfigDir()

	watchSet := make(map[string]struct{}, 256)
	var watchOrder []string
	addPath := func(p string) {
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		if _, dup := watchSet[clean]; dup {
			return
		}
		watchSet[clean] = struct{}{}
		watchOrder = append(watchOrder, clean)
	}
	walkTree := func(root string, skipDotGit bool) bool {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if skipDotGit && d.IsDir() && d.Name() == ".git" && p != root {
				return filepath.SkipDir
			}
			addPath(p)
			return nil
		})
		return err == nil
	}

	// 1. All 4 config roots + 4 lockfile paths + all recursive include/read paths.
	addLockPath := func(cfgPath string) {
		addPath(cfgPath)
		if lp, lErr := lockfile.PathForConfig(cfgPath); lErr == nil {
			addPath(lp)
		}
	}
	addLockPath(config.OrganizationConfigPath())
	addLockPath(filepath.Join(homeDir, ".agents", "config.yaml"))
	addLockPath(config.ProjectConfigPath(repoRoot))
	addLockPath(filepath.Join(localDir, ".agents", "config.local.yaml"))
	addPath(filepath.Join(localDir, ".gitignore"))
	for _, p := range sr.ConfigReadPaths {
		addPath(p)
	}

	// Reject saving if any pre-sync input changed concurrently while syncing.
	if len(input.PreState) > 0 && !verifyWatches(input.PreState) {
		return
	}

	// 2. Materialization manifests and ownership state directory.
	addPath(filepath.Join(repoRoot, ".agents", "materialization-manifest.yaml"))
	addPath(filepath.Join(homeDir, ".agents", "materialization-manifest.yaml"))
	addPath(filepath.Join(homeDir, ".agent-marketplace", "materialization-manifest.yaml"))
	stateHome := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(stateHome) {
		stateHome = filepath.Join(homeDir, ".local", "state")
	}
	ownershipDir := filepath.Join(stateHome, "agent-marketplace", "ownership")
	if info, err := os.Lstat(ownershipDir); err == nil && info.IsDir() {
		if !walkTree(ownershipDir, false) {
			return
		}
	} else {
		addPath(ownershipDir)
	}

	// 3. Exact-Git coordination directories + snapshots (metadata + consumed roots) and locked refs.
	exactGitDir := filepath.Join(cache.CacheDir(), "exact-git")
	addPath(exactGitDir)
	addPath(filepath.Join(exactGitDir, "locks"))
	addPath(filepath.Join(exactGitDir, "snapshots"))
	fetchByKey := make(map[string]string, len(sr.MergedCfg.Registries))
	for _, reg := range sr.MergedCfg.Registries {
		canonical, cErr := lockfile.CanonicalGitURL(reg.URL)
		if cErr != nil {
			canonical = config.NormalizeGitURL(reg.URL)
		}
		fetchByKey[canonical+"\x00"+reg.Ref] = reg.URL
	}
	lockedKeys := make(map[string]struct{}, len(input.LockMetadata))
	for _, meta := range input.LockMetadata {
		lockedKeys[meta.URL+"\x00"+meta.Ref] = struct{}{}
	}
	// Every configured registry must be backed by an exact lock (reject unlocked
	// mutable sources such as organization Git sources without an org lock).
	for key := range fetchByKey {
		if _, ok := lockedKeys[key]; !ok {
			return
		}
	}
	seenRefs := make(map[string]struct{}, len(input.LockMetadata))
	var lockedRefs []ConvergenceGitRef
	for _, meta := range input.LockMetadata {
		oid, pErr := cache.ParseGitOID(meta.Commit)
		if pErr != nil {
			return
		}
		roots := meta.RootPaths
		if len(roots) == 0 {
			roots = []string{"."}
		}
		for _, rootRel := range roots {
			normRoot, rErr := cache.NormalizeExactGitRoot(rootRel)
			if rErr != nil {
				return
			}
			snapPath, sErr := cache.AvailableExactGitSnapshotPath(meta.URL, oid, normRoot)
			if sErr != nil {
				return
			}
			addPath(filepath.Join(snapPath, ".git", "config"))
			addPath(filepath.Join(snapPath, ".git", "HEAD"))
			watchRoot := snapPath
			if normRoot != "." {
				watchRoot = filepath.Join(snapPath, filepath.FromSlash(normRoot))
			}
			if !walkTree(watchRoot, true) {
				return
			}
		}
		refKey := meta.URL + "\x00" + meta.Ref + "\x00" + oid.String()
		if _, dup := seenRefs[refKey]; !dup {
			seenRefs[refKey] = struct{}{}
			fetchURL := fetchByKey[meta.URL+"\x00"+meta.Ref]
			if fetchURL == "" {
				fetchURL = meta.URL
			}
			lockedRefs = append(lockedRefs, ConvergenceGitRef{
				CanonicalURL: meta.URL,
				FetchURL:     fetchURL,
				Ref:          meta.Ref,
				CommitHex:    oid.Hex(),
				Algorithm:    oid.Algorithm(),
				Scope:        string(meta.Scope),
			})
		}
	}
	if len(lockedRefs) == 0 {
		return
	}

	// 4. Materialized output directories, entries, and compiled link cache trees.
	cleanRepoRoot := filepath.Clean(repoRoot)
	cleanHomeDir := filepath.Clean(homeDir)
	seenCacheTrees := make(map[string]struct{})
	watchLinkOrTree := func(p string) bool {
		info, stErr := os.Lstat(p)
		if errors.Is(stErr, fs.ErrNotExist) {
			addPath(p)
			return true
		}
		if stErr != nil {
			return false
		}
		addPath(p)
		if info.Mode()&os.ModeSymlink != 0 {
			target, linkErr := os.Readlink(p)
			if linkErr != nil {
				return false
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(p), target)
			}
			target = filepath.Clean(target)
			if _, done := seenCacheTrees[target]; !done {
				seenCacheTrees[target] = struct{}{}
				if tInfo, tErr := os.Lstat(target); tErr == nil && tInfo.IsDir() {
					if !walkTree(target, false) {
						return false
					}
				} else {
					addPath(target)
				}
			}
		} else if info.IsDir() {
			if !walkTree(p, false) {
				return false
			}
		}
		return true
	}
	isMachineRoot := func(dir string) bool {
		if rel, err := filepath.Rel(cleanRepoRoot, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return false
		}
		return true
	}
	for _, tr := range sr.Report.TargetReports() {
		outDir := filepath.Clean(tr.OutDir)
		if outDir == "" {
			continue
		}
		if outDir == cleanRepoRoot || outDir == cleanHomeDir {
			for _, name := range tr.Written {
				addPath(filepath.Join(outDir, name))
			}
			for _, name := range tr.Skipped {
				addPath(filepath.Join(outDir, name))
			}
			continue
		}
		if isMachineRoot(outDir) {
			// Avoid walking unrelated user session/project trees under
			// machine harness homes (~/.claude, ~/.factory, $CODEX_HOME).
			// Watch the root dir, managed resource subdirectories, and exact
			// written/skipped entries.
			addPath(outDir)
			for _, sub := range []string{"skills", "commands", "agents", "rules"} {
				subPath := filepath.Join(outDir, sub)
				if info, stErr := os.Lstat(subPath); stErr == nil && info.IsDir() {
					if !walkTree(subPath, false) {
						return
					}
				} else {
					addPath(subPath)
				}
			}
			for _, name := range tr.Written {
				if !watchLinkOrTree(filepath.Join(outDir, name)) {
					return
				}
			}
			for _, name := range tr.Skipped {
				if !watchLinkOrTree(filepath.Join(outDir, name)) {
					return
				}
			}
			continue
		}
		addPath(outDir)
		entries, readErr := os.ReadDir(outDir)
		if errors.Is(readErr, fs.ErrNotExist) {
			continue
		}
		if readErr != nil {
			return
		}
		for _, entry := range entries {
			if !watchLinkOrTree(filepath.Join(outDir, entry.Name())) {
				return
			}
		}
	}

	watches := make([]ConvergenceWatch, 0, len(watchOrder))
	for _, p := range watchOrder {
		w, ok := statWatch(p)
		if !ok {
			return
		}
		watches = append(watches, w)
	}

	managed := CollectManagedPaths(sr.Resolved)
	codexPartitions, codexErr := CollectCodexBackupPartitions(sr.Resolved)
	hasMachineBackup := codexErr != nil || len(managed) > 0 || len(codexPartitions) > 0

	globalEnsured := input.GlobalConfigEnsured
	if !globalEnsured {
		if _, stErr := os.Stat(filepath.Join(homeDir, ".agents", "config.yaml")); stErr == nil {
			globalEnsured = true
		}
	}
	stamp := &ConvergenceStamp{
		Version:             input.Version,
		ExePath:             exe,
		ExeIdentity:         exeID,
		EnvHash:             currentEnvFingerprint(),
		DepTxnDir:           input.DepTxnDir,
		HasMachineBackup:    hasMachineBackup,
		GlobalConfigEnsured: globalEnsured,
		RegistryCount:       len(sr.MergedCfg.Registries),
		ResolvedCount:       len(sr.Resolved),
		LockedGitRefs:       lockedRefs,
		Watches:             watches,
	}
	encoded := encodeConvergenceStamp(stamp)
	if len(encoded) > maxConvergenceSize {
		return
	}
	dir := filepath.Dir(stampPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	if !verifyPrivateConvergenceDir(dir) {
		return
	}
	tmp, err := os.CreateTemp(dir, ".conv-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	_, wErr := tmp.Write(encoded)
	cErr := tmp.Close()
	if wErr != nil || cErr != nil {
		_ = os.Remove(tmpName)
		return
	}
	if err := os.Rename(tmpName, stampPath); err != nil {
		_ = os.Remove(tmpName)
	}
}

// TargetReports helper check: ensure materialize package import is used cleanly.
var _ = (*materialize.Report)(nil)

func encodeConvergenceStamp(s *ConvergenceStamp) []byte {
	var buf bytes.Buffer
	buf.Grow(256 + len(s.Watches)*128 + len(s.LockedGitRefs)*128)
	buf.WriteString(convergenceMagic)
	writeU32(&buf, convergenceVersion)
	writeStr(&buf, s.Version)
	writeStr(&buf, s.ExePath)
	writeIdentity(&buf, s.ExeIdentity)
	buf.Write(s.EnvHash[:])
	writeStr(&buf, s.DepTxnDir)
	var flags byte
	if s.HasMachineBackup {
		flags |= 1
	}
	if s.GlobalConfigEnsured {
		flags |= 2
	}
	buf.WriteByte(flags)
	writeU32(&buf, uint32(s.RegistryCount))
	writeU32(&buf, uint32(s.ResolvedCount))
	writeU32(&buf, uint32(len(s.LockedGitRefs)))
	for _, r := range s.LockedGitRefs {
		writeStr(&buf, r.CanonicalURL)
		writeStr(&buf, r.FetchURL)
		writeStr(&buf, r.Ref)
		writeStr(&buf, r.CommitHex)
		writeStr(&buf, r.Algorithm)
		writeStr(&buf, r.Scope)
	}
	writeU32(&buf, uint32(len(s.Watches)))
	for _, w := range s.Watches {
		writeStr(&buf, w.Path)
		if w.Exists {
			buf.WriteByte(1)
			writeIdentity(&buf, w.Identity)
		} else {
			buf.WriteByte(0)
		}
	}
	return buf.Bytes()
}

func decodeConvergenceStamp(raw []byte) (*ConvergenceStamp, bool) {
	r := bytes.NewReader(raw)
	var magic [4]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil || string(magic[:]) != convergenceMagic {
		return nil, false
	}
	ver, ok := readU32(r)
	if !ok || ver != convergenceVersion {
		return nil, false
	}
	s := &ConvergenceStamp{}
	if s.Version, ok = readStr(r); !ok {
		return nil, false
	}
	if s.ExePath, ok = readStr(r); !ok {
		return nil, false
	}
	if s.ExeIdentity, ok = readIdentity(r); !ok {
		return nil, false
	}
	if _, err := io.ReadFull(r, s.EnvHash[:]); err != nil {
		return nil, false
	}
	if s.DepTxnDir, ok = readStr(r); !ok {
		return nil, false
	}
	flags, err := r.ReadByte()
	if err != nil {
		return nil, false
	}
	s.HasMachineBackup = flags&1 != 0
	s.GlobalConfigEnsured = flags&2 != 0
	regCount, ok := readU32(r)
	if !ok {
		return nil, false
	}
	s.RegistryCount = int(regCount)
	resCount, ok := readU32(r)
	if !ok {
		return nil, false
	}
	s.ResolvedCount = int(resCount)
	refCount, ok := readU32(r)
	if !ok || refCount > 10000 {
		return nil, false
	}
	s.LockedGitRefs = make([]ConvergenceGitRef, refCount)
	for i := range s.LockedGitRefs {
		var ref ConvergenceGitRef
		if ref.CanonicalURL, ok = readStr(r); !ok {
			return nil, false
		}
		if ref.FetchURL, ok = readStr(r); !ok {
			return nil, false
		}
		if ref.Ref, ok = readStr(r); !ok {
			return nil, false
		}
		if ref.CommitHex, ok = readStr(r); !ok {
			return nil, false
		}
		if ref.Algorithm, ok = readStr(r); !ok {
			return nil, false
		}
		if ref.Scope, ok = readStr(r); !ok {
			return nil, false
		}
		s.LockedGitRefs[i] = ref
	}
	watchCount, ok := readU32(r)
	if !ok || watchCount > 500000 {
		return nil, false
	}
	s.Watches = make([]ConvergenceWatch, watchCount)
	for i := range s.Watches {
		var w ConvergenceWatch
		if w.Path, ok = readStr(r); !ok {
			return nil, false
		}
		existsByte, err := r.ReadByte()
		if err != nil {
			return nil, false
		}
		w.Exists = existsByte != 0
		if w.Exists {
			if w.Identity, ok = readIdentity(r); !ok {
				return nil, false
			}
		}
		s.Watches[i] = w
	}
	if r.Len() != 0 {
		return nil, false
	}
	return s, true
}

func writeU32(b *bytes.Buffer, v uint32) {
	var tmp [4]byte
	binary.LittleEndian.PutUint32(tmp[:], v)
	b.Write(tmp[:])
}

func readU32(r *bytes.Reader) (uint32, bool) {
	var tmp [4]byte
	if _, err := io.ReadFull(r, tmp[:]); err != nil {
		return 0, false
	}
	return binary.LittleEndian.Uint32(tmp[:]), true
}

func writeU64(b *bytes.Buffer, v uint64) {
	var tmp [8]byte
	binary.LittleEndian.PutUint64(tmp[:], v)
	b.Write(tmp[:])
}

func readU64(r *bytes.Reader) (uint64, bool) {
	var tmp [8]byte
	if _, err := io.ReadFull(r, tmp[:]); err != nil {
		return 0, false
	}
	return binary.LittleEndian.Uint64(tmp[:]), true
}

func writeStr(b *bytes.Buffer, s string) {
	writeU32(b, uint32(len(s)))
	b.WriteString(s)
}

func readStr(r *bytes.Reader) (string, bool) {
	n, ok := readU32(r)
	if !ok || int(n) > r.Len() {
		return "", false
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return "", false
	}
	return string(buf), true
}

func writeIdentity(b *bytes.Buffer, id fsboundary.Identity) {
	writeU64(b, id.Device)
	writeU64(b, id.Inode)
	writeU64(b, id.InodeHigh)
	writeU64(b, uint64(id.Size))
	writeU64(b, uint64(id.ModTimeNS))
	writeU64(b, uint64(id.ChangeTimeNS))
	writeU64(b, id.Links)
	writeU32(b, uint32(id.Mode))
	writeU32(b, id.UID)
}

func readIdentity(r *bytes.Reader) (fsboundary.Identity, bool) {
	var id fsboundary.Identity
	var ok bool
	var u uint64
	var u32 uint32
	if id.Device, ok = readU64(r); !ok {
		return id, false
	}
	if id.Inode, ok = readU64(r); !ok {
		return id, false
	}
	if id.InodeHigh, ok = readU64(r); !ok {
		return id, false
	}
	if u, ok = readU64(r); !ok {
		return id, false
	}
	id.Size = int64(u)
	if u, ok = readU64(r); !ok {
		return id, false
	}
	id.ModTimeNS = int64(u)
	if u, ok = readU64(r); !ok {
		return id, false
	}
	id.ChangeTimeNS = int64(u)
	if id.Links, ok = readU64(r); !ok {
		return id, false
	}
	if u32, ok = readU32(r); !ok {
		return id, false
	}
	id.Mode = os.FileMode(u32)
	if id.UID, ok = readU32(r); !ok {
		return id, false
	}
	return id, true
}
