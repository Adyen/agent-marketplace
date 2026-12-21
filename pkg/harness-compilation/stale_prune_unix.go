//go:build unix

package harnesscompile

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"golang.org/x/sys/unix"
)

const stalePruneSupported = true

func removeStaleFileCandidate(path string, candidate StaleFileCandidate, beforeRename func() error) (removed bool, err error) {
	unchanged, err := RevalidateStaleFileCandidate(path, candidate)
	if err != nil {
		return false, err
	}
	if !unchanged {
		return false, fmt.Errorf("%w: %s", ErrStalePruneConflict, candidate.Path)
	}

	parentPath := filepath.Dir(path)
	parentFD, err := unix.Open(parentPath, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return false, fmt.Errorf("open stale candidate parent: %w", err)
	}
	defer func() {
		if closeErr := unix.Close(parentFD); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	if err := verifyStaleParentFD(parentFD, candidate, parentPath); err != nil {
		return false, err
	}

	quarantine, reservation, err := createStaleQuarantine(parentFD)
	if quarantine == "" {
		return false, err
	}
	reserved := StaleFileCandidate{Info: reservation, Digest: sha256.Sum256(nil)}
	quarantineActive := true
	defer func() {
		if !quarantineActive {
			return
		}
		matches, inspectErr := staleCandidateFileMatches(parentFD, quarantine, reserved)
		if errors.Is(inspectErr, fs.ErrNotExist) {
			return
		}
		if inspectErr != nil || !matches {
			err = errors.Join(err, ErrStalePruneConflict, inspectErr)
			return
		}
		if removeErr := unix.Unlinkat(parentFD, quarantine, 0); removeErr != nil {
			err = errors.Join(err, removeErr)
		}
	}()
	if err != nil {
		return false, err
	}
	if beforeRename != nil {
		if err := beforeRename(); err != nil {
			return false, err
		}
	}
	slog.Debug("SDK stale payload ready for quarantine", "path", path, "phase", "sdk-stale-quarantine")
	matchesReservation, inspectErr := staleCandidateFileMatches(parentFD, quarantine, reserved)
	if inspectErr != nil || !matchesReservation {
		return false, errors.Join(ErrStalePruneConflict, inspectErr)
	}
	if err := unix.Renameat(parentFD, filepath.Base(path), parentFD, quarantine); err != nil {
		if err == unix.ENOENT {
			return false, nil
		}
		return false, fmt.Errorf("quarantine stale candidate %q: %w", candidate.Path, err)
	}

	var quarantined unix.Stat_t
	if statErr := unix.Fstatat(parentFD, quarantine, &quarantined, unix.AT_SYMLINK_NOFOLLOW); statErr != nil {
		quarantineActive = false
		return false, errors.Join(ErrStalePruneConflict, statErr)
	}
	matches, verifyErr := staleCandidateFileMatches(parentFD, quarantine, candidate)
	if verifyErr == nil && matches {
		slog.Debug("SDK stale quarantine payload verified for removal", "path", filepath.Join(parentPath, quarantine), "phase", "sdk-stale-quarantine-remove")
		matches, verifyErr = staleCandidateFileMatches(parentFD, quarantine, candidate)
		if verifyErr != nil || !matches {
			quarantineActive = false
			return false, errors.Join(ErrStalePruneConflict, verifyErr)
		}
		if err := unix.Unlinkat(parentFD, quarantine, 0); err != nil {
			quarantineActive = false
			return false, fmt.Errorf("remove quarantined stale candidate %q: %w", candidate.Path, err)
		}
		quarantineActive = false
		return true, nil
	}

	conflict := fmt.Errorf("%w: %s", ErrStalePruneConflict, candidate.Path)
	if verifyErr != nil {
		conflict = errors.Join(conflict, verifyErr)
	}
	slog.Debug("SDK stale quarantine payload refused before restoration", "path", filepath.Join(parentPath, quarantine), "phase", "sdk-stale-quarantine-restore")
	if restoreErr := restoreStaleQuarantine(parentFD, quarantine, filepath.Base(path), quarantined); restoreErr != nil {
		quarantineActive = false
		return false, errors.Join(conflict, fmt.Errorf("stale candidate %q preserved in quarantine %q: %w", candidate.Path, quarantine, restoreErr))
	}
	quarantineActive = false
	return false, conflict
}

func verifyStaleParentFD(parentFD int, candidate StaleFileCandidate, parentPath string) error {
	duplicate, err := unix.Dup(parentFD)
	if err != nil {
		return fmt.Errorf("duplicate stale candidate parent descriptor: %w", err)
	}
	parentFile := os.NewFile(uintptr(duplicate), "stale-parent")
	defer func() { _ = parentFile.Close() }()
	parent, err := parentFile.Stat()
	if err != nil {
		return fmt.Errorf("stat stale candidate parent: %w", err)
	}
	var expected fs.FileInfo
	for _, snapshot := range candidate.parents {
		if snapshot.path == parentPath {
			expected = snapshot.info
			break
		}
	}
	if expected == nil || !parent.IsDir() || parent.Mode()&os.ModeSymlink != 0 || !os.SameFile(expected, parent) {
		return fmt.Errorf("%w: stale candidate parent changed", ErrStalePruneConflict)
	}
	return nil
}

func createStaleQuarantine(parentFD int) (string, fs.FileInfo, error) {
	for range 32 {
		var token [12]byte
		if _, err := rand.Read(token[:]); err != nil {
			return "", nil, fmt.Errorf("generate stale quarantine name: %w", err)
		}
		name := ".agent-marketplace-stale-" + hex.EncodeToString(token[:])
		fd, err := unix.Openat(parentFD, name, unix.O_CREAT|unix.O_EXCL|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
		if err == nil {
			file := os.NewFile(uintptr(fd), name)
			info, inspectErr := file.Stat()
			if closeErr := file.Close(); closeErr != nil {
				inspectErr = errors.Join(inspectErr, closeErr)
			}
			if inspectErr != nil {
				return name, info, inspectErr
			}
			return name, info, nil
		}
		if err != unix.EEXIST {
			return "", nil, fmt.Errorf("create stale quarantine: %w", err)
		}
	}
	return "", nil, errors.New("create stale quarantine: exhausted unique names")
}

func staleCandidateFileMatches(parentFD int, name string, candidate StaleFileCandidate) (matches bool, err error) {
	fd, err := unix.Openat(parentFD, name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return false, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	info, err := file.Stat()
	if err != nil {
		return false, err
	}
	if candidate.Info == nil || !info.Mode().IsRegular() || !os.SameFile(candidate.Info, info) {
		return false, nil
	}
	expected, err := fsboundary.FileInfoIdentity(info)
	if err != nil {
		return false, err
	}
	digest, err := digestOpenFile(file, expected)
	if err != nil {
		return false, err
	}
	return digest == candidate.Digest, nil
}

func restoreStaleQuarantine(parentFD int, quarantine, destination string, expected unix.Stat_t) error {
	for step := range 2 {
		var current unix.Stat_t
		if err := unix.Fstatat(parentFD, quarantine, &current, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return err
		}
		if current.Dev != expected.Dev || current.Ino != expected.Ino || current.Mode != expected.Mode || current.Size != expected.Size || current.Nlink != expected.Nlink {
			return fsboundary.ErrGenerationConflict
		}
		if step == 1 {
			return unix.Unlinkat(parentFD, quarantine, 0)
		}
		if err := unix.Linkat(parentFD, quarantine, parentFD, destination, 0); err != nil {
			return err
		}
		expected.Nlink++
		slog.Debug("SDK observed quarantine generation restored", "path", quarantine, "phase", "sdk-stale-quarantine-restore-linked")
	}
	return nil
}
