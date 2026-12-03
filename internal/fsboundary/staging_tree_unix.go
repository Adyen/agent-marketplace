//go:build linux || darwin

package fsboundary

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// PublishTree stages a tree and publishes it at the first missing path component.
func (d *Dir) PublishTree(rel string, populate func(*Dir) error) (err error) {
	if d == nil || populate == nil {
		return fmt.Errorf("%w: captured directory and population function are required", ErrUnsafePath)
	}
	parts, err := splitRelative(rel)
	if err != nil {
		return err
	}
	current, err := openComponent(d.file, ".")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, current.Close()) }()
	currentPath := d.path
	for i, name := range parts {
		if i == len(parts)-1 {
			var stat unix.Stat_t
			statErr := unix.Fstatat(int(current.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW)
			if statErr == nil {
				return fmt.Errorf("publish tree %s: %w", filepath.Join(currentPath, name), fs.ErrExist)
			}
			if !errors.Is(statErr, unix.ENOENT) {
				return fmt.Errorf("inspect tree destination %s: %w", filepath.Join(currentPath, name), statErr)
			}
			return publishMissingTree(current, currentPath, parts[i:], populate)
		}
		next, openErr := openComponent(current, name)
		if errors.Is(openErr, fs.ErrNotExist) {
			return publishMissingTree(current, currentPath, parts[i:], populate)
		}
		if openErr != nil {
			return fmt.Errorf("open tree destination parent %s: %w", filepath.Join(currentPath, name), openErr)
		}
		_ = current.Close()
		current = next
		currentPath = filepath.Join(currentPath, name)
	}
	return fmt.Errorf("%w: empty tree destination", ErrUnsafePath)
}

func publishMissingTree(parentFile *os.File, parentPath string, parts []string, populate func(*Dir) error) (err error) {
	parentID, err := identityOf(parentFile)
	if err != nil {
		return err
	}
	parent := &Dir{file: parentFile, path: parentPath, id: parentID}
	stage, stageName, err := parent.createTempDir()
	if err != nil {
		return err
	}
	var target *Dir
	published := false
	defer func() {
		if target != nil {
			err = errors.Join(err, target.Close())
		}
		if stage != nil {
			if !published {
				err = errors.Join(err, removeStagedContents(stage))
			}
			err = errors.Join(err, stage.Close())
		}
		if removeErr := parent.Rmdir(stageName); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
	}()
	targetPath := filepath.Join(parts...)
	target, err = stage.EnsurePath(targetPath)
	if err != nil {
		return fmt.Errorf("stage output tree: %w", err)
	}
	if err = populate(target); err != nil {
		return err
	}
	if err = target.Sync(); err != nil {
		return fmt.Errorf("sync staged package: %w", err)
	}
	if err = target.Close(); err != nil {
		target = nil
		return err
	}
	target = nil
	current, openErr := OpenDir(parent.path)
	if openErr != nil {
		return fmt.Errorf("%w: captured output parent is no longer reachable: %w", ErrGenerationConflict, openErr)
	}
	sameParent := parent.id.SameObject(current.id)
	closeErr := current.Close()
	if closeErr != nil {
		return closeErr
	}
	if !sameParent {
		return fmt.Errorf("%w: captured output parent was replaced", ErrGenerationConflict)
	}
	if err = renameTreeNoReplace(int(stage.file.Fd()), parts[0], int(parent.file.Fd()), parts[0]); err != nil {
		return fmt.Errorf("publish output tree %s: %w", filepath.Join(parentPath, parts[0]), err)
	}
	published = true
	if err = parent.Sync(); err != nil {
		return fmt.Errorf("%w: sync published output tree: %w", ErrDurabilityUncertain, err)
	}
	if err = stage.Sync(); err != nil {
		return fmt.Errorf("%w: sync staging directory: %w", ErrDurabilityUncertain, err)
	}
	return nil
}

func (d *Dir) createTempDir() (*Dir, string, error) {
	var token [16]byte
	for attempts := 0; attempts < 64; attempts++ {
		if _, err := rand.Read(token[:]); err != nil {
			return nil, "", fmt.Errorf("generate staging directory name: %w", err)
		}
		name := ".am-pack-stage-" + hex.EncodeToString(token[:])
		if err := d.Mkdir(name, 0o700); err != nil {
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			return nil, "", fmt.Errorf("create private staging directory: %w", err)
		}
		stage, err := d.OpenPath(name)
		if err != nil {
			_ = d.Rmdir(name)
			return nil, "", err
		}
		return stage, name, nil
	}
	return nil, "", errors.New("create private staging directory: name collision exhaustion")
}

func removeStagedContents(dir *Dir) (err error) {
	root, err := dir.NativeRoot()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	entries, err := directory.ReadDir(-1)
	err = errors.Join(err, directory.Close())
	if err != nil {
		return err
	}
	for _, entry := range entries {
		err = errors.Join(err, root.RemoveAll(entry.Name()))
	}
	return err
}
