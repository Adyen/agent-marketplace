package harnesscompile

import (
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
)

// ErrStalePruneConflict reports that a stale output changed after it was
// selected for pruning. The changed path is intentionally preserved.
var ErrStalePruneConflict = errors.New("stale output changed during pruning")

// StaleFileCandidate is the no-follow identity snapshot captured when sync
// discovers an output that is not in the desired artifact set. Consumers that
// publish in a later transaction must pass these candidates back to
// RevalidateStaleFileCandidate before removing them.
type StaleFileCandidate struct {
	Path    string
	Info    fs.FileInfo
	Digest  [sha256.Size]byte
	parents []staleParentSnapshot
}

type staleParentSnapshot struct {
	path string
	info fs.FileInfo
}

func staleParentsUnchanged(parents []staleParentSnapshot) (bool, error) {
	for _, parent := range parents {
		current, err := os.Lstat(parent.path)
		if err != nil {
			if os.IsNotExist(err) {
				return false, nil
			}
			return false, err
		}
		if !current.IsDir() || current.Mode()&os.ModeSymlink != 0 || !os.SameFile(parent.info, current) {
			return false, nil
		}
	}
	return true, nil
}

// RevalidateStaleFileCandidate checks the candidate's inode, parent
// components, and bytes without following a symlink. It returns false when
// the path or any parent disappeared or changed; callers must preserve it.
func RevalidateStaleFileCandidate(path string, candidate StaleFileCandidate) (bool, error) {
	parentsOK, err := staleParentsUnchanged(candidate.parents)
	if err != nil || !parentsOK {
		return false, err
	}
	current, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if candidate.Info == nil || !candidate.Info.Mode().IsRegular() || !current.Mode().IsRegular() || !os.SameFile(candidate.Info, current) {
		return false, nil
	}
	digest, err := digestNoFollow(path, candidate.Info)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, fsboundary.ErrGenerationConflict) {
			return false, nil
		}
		return false, err
	}
	if digest != candidate.Digest {
		return false, nil
	}
	after, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	parentsOK, err = staleParentsUnchanged(candidate.parents)
	if err != nil || !parentsOK {
		return false, err
	}
	return after.Mode().IsRegular() && os.SameFile(current, after), nil
}

func digestOpenFile(file *os.File, expected fsboundary.Identity) ([sha256.Size]byte, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return [sha256.Size]byte{}, err
	}
	before, err := fsboundary.FileIdentity(file)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	if !before.Mode.IsRegular() || before.Links != 1 {
		return [sha256.Size]byte{}, fsboundary.ErrUnsafeFile
	}
	if !before.SameState(expected) {
		return [sha256.Size]byte{}, fsboundary.ErrGenerationConflict
	}
	data, identity, err := fsboundary.ReadFile(file, expected.Size)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	if !identity.SameState(before) {
		return [sha256.Size]byte{}, fsboundary.ErrGenerationConflict
	}
	return sha256.Sum256(data), nil
}

func digestNoFollow(path string, expected fs.FileInfo) (digest [sha256.Size]byte, err error) {
	if expected == nil {
		return digest, fsboundary.ErrGenerationConflict
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return digest, err
	}
	root, err := fsboundary.OpenDir(filepath.Dir(absolute))
	if err != nil {
		return digest, err
	}
	defer func() {
		if closeErr := root.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	return digestCapturedNoFollow(root, filepath.Base(absolute), path, expected)
}

func digestCapturedNoFollow(parent *fsboundary.Dir, name, path string, expected fs.FileInfo) (digest [sha256.Size]byte, err error) {
	if expected == nil {
		return digest, fsboundary.ErrGenerationConflict
	}
	file, opened, err := parent.OpenFile(name)
	if err != nil {
		return digest, err
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	original, err := fsboundary.FileInfoIdentity(expected)
	if err != nil {
		return digest, err
	}
	if !opened.SameState(original) {
		return digest, fsboundary.ErrGenerationConflict
	}
	slog.Debug("SDK stale payload admitted", "path", path, "phase", "sdk-stale-read")
	return digestOpenFile(file, original)
}
