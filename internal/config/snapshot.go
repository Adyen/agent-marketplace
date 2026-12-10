package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// FileSnapshot is a byte-for-byte snapshot of one config file. It follows an
// existing symlink to its regular target so restoring an edit preserves the
// link rather than replacing it with a regular file.
type FileSnapshot struct {
	path    string
	target  string
	existed bool
	mode    os.FileMode
	data    []byte
}

// ConfigFileCommit identifies the exact bytes committed by one config edit.
// Generation is a digest of Bytes and is retained as a cheap compare-and-swap
// token for rollback guards.
type ConfigFileCommit struct {
	Bytes      []byte
	Generation string
}

// NewConfigFileCommit returns a compare-and-swap token for committed config
// bytes. Callers that perform an edit through an older config API can use this
// to guard a later rollback with FileSnapshot.RestoreIfCurrent.
func NewConfigFileCommit(data []byte) ConfigFileCommit {
	sum := sha256.Sum256(data)
	return ConfigFileCommit{Bytes: bytes.Clone(data), Generation: "sha256:" + hex.EncodeToString(sum[:])}
}

// SnapshotConfigFile snapshots path when it is absent or a regular file. An
// existing symlink is allowed only when it resolves to a regular file. Other
// file types are rejected before a caller can mutate the config.
func SnapshotConfigFile(path string) (*FileSnapshot, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve config snapshot path %q: %w", path, err)
	}
	snapshot := &FileSnapshot{path: filepath.Clean(absolute), target: filepath.Clean(absolute)}
	info, err := os.Lstat(snapshot.path)
	if err != nil {
		if os.IsNotExist(err) {
			return snapshot, nil
		}
		return nil, fmt.Errorf("stat config snapshot %q: %w", path, err)
	}
	resolvedTarget, err := filepath.EvalSymlinks(snapshot.path)
	if err != nil {
		return nil, fmt.Errorf("resolve config snapshot %q: %w", path, err)
	}
	snapshot.target = filepath.Clean(resolvedTarget)
	if info.Mode()&os.ModeSymlink != 0 {
		info, err = os.Lstat(snapshot.target)
		if err != nil {
			return nil, fmt.Errorf("stat config snapshot target %q: %w", snapshot.target, err)
		}
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("config snapshot %q is not a regular file", path)
	}
	data, err := os.ReadFile(snapshot.target)
	if err != nil {
		return nil, fmt.Errorf("read config snapshot %q: %w", path, err)
	}
	snapshot.existed = true
	snapshot.mode = info.Mode().Perm()
	snapshot.data = data
	return snapshot, nil
}
