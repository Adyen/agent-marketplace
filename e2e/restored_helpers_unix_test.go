//go:build !windows

package e2e_test

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

const concurrencyHandshakeTimeout = 10 * time.Second

func lookInPath(pathList, name string) (string, bool) {
	for _, dir := range filepath.SplitList(pathList) {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, name)
		fi, err := os.Stat(p)
		if err != nil || fi.IsDir() || fi.Mode().Perm()&0o111 == 0 {
			continue
		}
		return p, true
	}
	return "", false
}

func prepareOwnershipPause(t *testing.T, env *Env, org string) (string, []byte) {
	t.Helper()
	result := env.RunAMWithEnv(map[string]string{"AGENT_MARKETPLACE_V3_ORG_CONFIG": org}, "sync", "--no-backup")
	if result.ExitCode != 0 {
		t.Fatalf("seed ownership proof: %s", result.Combined)
	}
	stateRoot := filepath.Join(env.home, ".local", "state", "agent-marketplace", "ownership")
	proof := findAnyFile(t, stateRoot, "state.json")
	info, err := os.Lstat(proof)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("sync did not create regular ownership proof: %v", err)
	}
	path := filepath.Join(t.TempDir(), "ownership-pause")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, []byte{1}
}

func findAnyFile(t *testing.T, root, name string) string {
	t.Helper()
	var found string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info == nil || info.IsDir() {
			return nil
		}
		if filepath.Base(path) == name {
			found = path
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return found
}

func openFIFOWriter(t *testing.T, path string, processDone <-chan struct{}, result *ExecResult) *os.File {
	t.Helper()
	deadline := time.NewTimer(concurrencyHandshakeTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		fd, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
		if err == nil {
			return os.NewFile(uintptr(fd), path)
		}
		if !errors.Is(err, syscall.ENXIO) {
			t.Fatalf("open FIFO writer %s: %v", path, err)
		}
		select {
		case <-processDone:
			t.Fatalf("sync exited before opening FIFO reader (exit=%d):\n%s", result.ExitCode, result.Combined)
		case <-deadline.C:
			t.Fatal("timed out waiting for sync to open FIFO reader")
		case <-ticker.C:
		}
	}
}

func waitForProcess(t *testing.T, name string, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(concurrencyHandshakeTimeout):
		t.Fatalf("timed out waiting for %s subprocess", name)
	}
}
