package pipeline

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/resolver"
)

func TestConvergenceStampCodecRoundTripAndCorruptRejection(t *testing.T) {
	stamp := &ConvergenceStamp{
		Version:             "v1.2.3",
		ExePath:             "/usr/local/bin/agent-marketplace",
		ExeIdentity:         fsboundary.Identity{Device: 1, Inode: 2, Size: 1024, ModTimeNS: 3, ChangeTimeNS: 4, Links: 1, Mode: 0o755, UID: 501},
		EnvHash:             currentEnvFingerprint(),
		DepTxnDir:           "/tmp/state",
		HasMachineBackup:    true,
		GlobalConfigEnsured: true,
		RegistryCount:       4,
		ResolvedCount:       120,
		LockedGitRefs: []ConvergenceGitRef{{
			CanonicalURL: "file:///tmp/repo",
			FetchURL:     "file:///tmp/repo.git",
			Ref:          "main",
			CommitHex:    "0123456789abcdef0123456789abcdef01234567",
			Algorithm:    "sha1",
			Scope:        "repo",
		}},
		Watches: []ConvergenceWatch{
			{Path: "/tmp/present", Exists: true, Identity: fsboundary.Identity{Device: 1, Inode: 9, Size: 42, ModTimeNS: 10, ChangeTimeNS: 11, Links: 1, Mode: 0o644}},
			{Path: "/tmp/absent", Exists: false},
		},
	}
	raw := encodeConvergenceStamp(stamp)
	got, ok := decodeConvergenceStamp(raw)
	if !ok {
		t.Fatalf("decodeConvergenceStamp failed on valid payload")
	}
	if got.Version != stamp.Version || got.RegistryCount != stamp.RegistryCount || len(got.Watches) != len(stamp.Watches) || len(got.LockedGitRefs) != 1 {
		t.Fatalf("decoded mismatch: %+v", got)
	}
	// Truncated, bad magic, and trailing bytes must all be rejected cleanly.
	if _, ok := decodeConvergenceStamp(raw[:len(raw)-1]); ok {
		t.Fatalf("truncated stamp accepted")
	}
	if _, ok := decodeConvergenceStamp(append(append([]byte(nil), raw...), 0xff)); ok {
		t.Fatalf("trailing-garbage stamp accepted")
	}
	badMagic := append([]byte(nil), raw...)
	badMagic[0] = 'X'
	if _, ok := decodeConvergenceStamp(badMagic); ok {
		t.Fatalf("bad-magic stamp accepted")
	}
}

func TestConvergenceWatchInvalidation(t *testing.T) {
	dir := t.TempDir()
	present := filepath.Join(dir, "file.txt")
	absent := filepath.Join(dir, "absent.yaml")
	if err := os.WriteFile(present, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wPresent, ok := statWatch(present)
	if !ok || !wPresent.Exists {
		t.Fatalf("statWatch(present) failed")
	}
	wAbsent, ok := statWatch(absent)
	if !ok || wAbsent.Exists {
		t.Fatalf("statWatch(absent) failed")
	}
	wDir, ok := statWatch(dir)
	if !ok || !wDir.Exists {
		t.Fatalf("statWatch(dir) failed")
	}
	if !verifyWatches([]ConvergenceWatch{wPresent, wAbsent, wDir}) {
		t.Fatalf("clean watches failed verification")
	}

	// Same-length overwrite must invalidate via ctime/mtime.
	if err := os.WriteFile(present, []byte("world\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if verifyWatch(wPresent) {
		t.Fatalf("same-length file modification did not invalidate watch")
	}

	// Creating a previously absent file must invalidate both absent and dir watches.
	if err := os.WriteFile(absent, []byte("apiVersion: agent-marketplace/v4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if verifyWatch(wAbsent) {
		t.Fatalf("creation of previously absent file did not invalidate watch")
	}
	if verifyWatch(wDir) {
		t.Fatalf("adding entry to directory did not invalidate dir watch")
	}
}

func TestConvergenceCheckAndUpdateUpstreamDetection(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	repo := filepath.Join(root, "repo")
	stateDir := filepath.Join(home, ".local", "state")
	cacheDir := filepath.Join(home, ".cache")
	for _, d := range []string{home, repo, stateDir, cacheDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", cacheDir)
	t.Setenv("XDG_STATE_HOME", stateDir)

	// Seed a bare Git repo.
	work := filepath.Join(root, "work")
	bare := filepath.Join(root, "bare.git")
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
		return string(out)
	}
	runGit("", "init", "-b", "main", work)
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(work, "add", ".")
	runGit(work, "-c", "commit.gpgsign=false", "commit", "-m", "v1")
	runGit("", "clone", "--bare", work, bare)

	oidHex, ok := cache.ResolveLocalFileRefCommit("file://"+bare, "main")
	if !ok || len(oidHex) != 40 {
		t.Fatalf("ResolveLocalFileRefCommit failed: %q %v", oidHex, ok)
	}

	ws, err := WorkspaceForRoots(repo, repo)
	if err != nil {
		t.Fatal(err)
	}
	depDir := filepath.Join(stateDir, "agent-marketplace")
	exe, exeID, ok := currentBinaryFingerprint()
	if !ok {
		t.Fatal("currentBinaryFingerprint failed")
	}
	wRepo, ok := statWatch(repo)
	if !ok {
		t.Fatal("statWatch(repo) failed")
	}
	stamp := &ConvergenceStamp{
		Version:             "test",
		ExePath:             exe,
		ExeIdentity:         exeID,
		EnvHash:             currentEnvFingerprint(),
		DepTxnDir:           depDir,
		GlobalConfigEnsured: true,
		RegistryCount:       1,
		ResolvedCount:       1,
		LockedGitRefs: []ConvergenceGitRef{{
			CanonicalURL: "file://" + bare,
			FetchURL:     "file://" + bare,
			Ref:          "main",
			CommitHex:    oidHex,
			Algorithm:    "sha1",
			Scope:        "repo",
		}},
		Watches: []ConvergenceWatch{wRepo},
	}
	stampPath, err := convergenceStampPath(ws)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(stampPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stampPath, encodeConvergenceStamp(stamp), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := ConvergenceCheckOptions{
		Workspace:           ws,
		Version:             "test",
		DepTxnDir:           depDir,
		RequireGlobalConfig: true,
		AllowMachineBackup:  true,
	}
	if _, hit := CheckSyncConvergence(opts); !hit {
		t.Fatalf("expected CheckSyncConvergence hit")
	}
	if _, hit := CheckUpdateConvergence(context.Background(), opts, nil); !hit {
		t.Fatalf("expected CheckUpdateConvergence hit before upstream push")
	}

	// Logging env var changes must NOT invalidate.
	t.Setenv("AGENT_MARKETPLACE_LOG_LEVEL", "debug")
	if _, hit := CheckSyncConvergence(opts); !hit {
		t.Fatalf("logging env change unexpectedly invalidated convergence")
	}

	// Non-logging env var changes (including OpenCode & Git common dir) MUST invalidate.
	for _, kv := range [][2]string{
		{"CODEX_HOME", filepath.Join(root, "other-codex")},
		{"OPENCODE_CONFIG_DIR", filepath.Join(root, "other-opencode")},
		{"OPENCODE_CONFIG", filepath.Join(root, "other-opencode.json")},
		{"GIT_COMMON_DIR", filepath.Join(root, "other-common-git")},
	} {
		orig, had := os.LookupEnv(kv[0])
		t.Setenv(kv[0], kv[1])
		if _, hit := CheckSyncConvergence(opts); hit {
			t.Fatalf("%s change did not invalidate convergence", kv[0])
		}
		if had {
			_ = os.Setenv(kv[0], orig)
		} else {
			_ = os.Unsetenv(kv[0])
		}
	}
	// Restore original env by updating stamp env hash for remaining checks.
	stamp.EnvHash = currentEnvFingerprint()
	if err := os.WriteFile(stampPath, encodeConvergenceStamp(stamp), 0o600); err != nil {
		t.Fatal(err)
	}

	// Insecure stamp file permissions MUST fail closed.
	if err := os.Chmod(stampPath, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, hit := CheckSyncConvergence(opts); hit {
		t.Fatalf("CheckSyncConvergence accepted world-readable 0644 stamp file")
	}
	if err := os.Chmod(stampPath, 0o600); err != nil {
		t.Fatal(err)
	}

	// Insecure stamp directory permissions MUST fail closed.
	if err := os.Chmod(filepath.Dir(stampPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, hit := CheckSyncConvergence(opts); hit {
		t.Fatalf("CheckSyncConvergence accepted 0755 stamp directory")
	}
	if err := os.Chmod(filepath.Dir(stampPath), 0o700); err != nil {
		t.Fatal(err)
	}

	// Push a new commit upstream: CheckUpdateConvergence MUST miss.
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(work, "add", ".")
	runGit(work, "-c", "commit.gpgsign=false", "commit", "-m", "v2")
	runGit(work, "push", bare, "main")
	if _, hit := CheckUpdateConvergence(context.Background(), opts, nil); hit {
		t.Fatalf("CheckUpdateConvergence hit after upstream commit was pushed")
	}
}

func TestSaveSyncConvergenceRejectsUnlockedRegistryAndPreStateDrift(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))

	ws, err := WorkspaceForRoots(repo, repo)
	if err != nil {
		t.Fatal(err)
	}
	stampPath, err := convergenceStampPath(ws)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(repo, ".agents", "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("apiVersion: agent-marketplace/v4\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// H1: An unlocked registry (present in MergedCfg.Registries without
	// matching LockMetadata) must refuse to write a convergence stamp.
	SaveSyncConvergence(ConvergenceSaveInput{
		Workspace: ws,
		Version:   "test",
		DepTxnDir: filepath.Join(home, ".local", "state", "agent-marketplace"),
		SyncResult: SyncResult{
			ResolveResult: ResolveResult{
				MergedCfg: &config.Config{
					Registries: []config.RegistryEntry{
						{URL: "https://example.invalid/locked.git", Ref: "main"},
						{URL: "https://example.invalid/unlocked-org.git", Ref: "main"},
					},
				},
				Resolved: make([]resolver.ResolvedArtifact, 1),
			},
			Report: &materialize.Report{},
		},
		LockMetadata: []LockMetadata{
			{URL: "https://example.invalid/locked", Ref: "main", Commit: "sha1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		},
	})
	if _, err := os.Lstat(stampPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected unlocked registry to refuse saving stamp, got err=%v", err)
	}

	// M1: Concurrent pre-state edit during sync must refuse to write a stamp.
	preState := CaptureConvergencePreState(ws)
	if err := os.WriteFile(cfgPath, []byte("apiVersion: agent-marketplace/v4\n# edited mid-sync\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if verifyWatches(preState) {
		t.Fatalf("expected preState verification to detect mid-sync config edit")
	}
}
