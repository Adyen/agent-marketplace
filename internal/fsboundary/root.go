package fsboundary

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

func (d *Dir) OpenRoot(rel string) (*Dir, error) {
	return d.openPath(rel, false, true, false, 0, nil)
}

func (d *Dir) OpenContainedRoot(rel string) (*Dir, error) {
	return d.openPath(rel, false, true, true, 0, nil)
}

func (d *Dir) OpenPath(rel string) (*Dir, error) {
	return d.openPath(rel, false, false, false, 0, nil)
}

func (d *Dir) EnsureRoot(rel string) (*Dir, error) {
	return d.EnsureRootTracking(rel, nil)
}

func (d *Dir) EnsurePath(rel string) (*Dir, error) {
	return d.EnsurePathTracking(rel, nil)
}

// EnsureRootTracking is EnsureRoot with optional attempt-local cleanup records.
func (d *Dir) EnsureRootTracking(rel string, created *DirectoryCreations) (*Dir, error) {
	return d.openPath(rel, true, true, false, 0, created)
}

// EnsurePathTracking is EnsurePath with optional attempt-local cleanup records.
func (d *Dir) EnsurePathTracking(rel string, created *DirectoryCreations) (*Dir, error) {
	return d.openPath(rel, true, false, false, 0, created)
}

func (d *Dir) openPath(rel string, create, rootLink, strictScope bool, hops int, created *DirectoryCreations) (*Dir, error) {
	if hops > maxLinkHops {
		return nil, fmt.Errorf("%w: directory link chain exceeds %d hops from %s", ErrUnsafePath, maxLinkHops, d.path)
	}
	var parts []string
	if rel != "." && rel != "" {
		var err error
		parts, err = splitRelative(rel)
		if err != nil {
			return nil, err
		}
	}
	current, err := openComponent(d.file, ".")
	if err != nil {
		return nil, err
	}
	defer func() {
		if current != nil {
			_ = current.Close()
		}
	}()
	path := d.path
	for i, name := range parts {
		next, err := openComponent(current, name)
		if errors.Is(err, fs.ErrNotExist) && create {
			if created != nil {
				next, err = created.create(current, name, openComponent)
				switch {
				case err == nil:
				case errors.Is(err, fs.ErrExist):
					next, err = openComponent(current, name)
				default:
					return nil, fmt.Errorf("create output directory %s: %w", filepath.Join(path, name), err)
				}
			} else {
				if mkdirErr := mkdirAt(current, name, 0o755); mkdirErr != nil && !errors.Is(mkdirErr, fs.ErrExist) {
					return nil, fmt.Errorf("create output directory %s: %w", filepath.Join(path, name), mkdirErr)
				}
				next, err = openComponent(current, name)
			}
		}
		if err != nil && rootLink && (strictScope || i == len(parts)-1) && errors.Is(err, ErrUnsafePath) {
			linkPath := filepath.Join(path, name)
			if !isSymlinkAt(current, name) {
				return nil, err
			}
			text, err := readLink(current, name)
			if err != nil {
				return nil, err
			}
			seen := false
			for _, component := range strings.Split(text, string(filepath.Separator)) {
				if component == ".." && seen {
					return nil, fmt.Errorf("%w: non-leading parent component in directory link: %s", ErrUnsafePath, linkPath)
				}
				seen = seen || component != "" && component != "." && component != ".."
			}
			candidate := text
			if !filepath.IsAbs(candidate) {
				candidate = filepath.Join(path, text)
			}
			candidate = filepath.Clean(candidate)
			targetRel, err := filepath.Rel(d.path, candidate)
			if err != nil || targetRel == ".." || strings.HasPrefix(targetRel, ".."+string(filepath.Separator)) || filepath.IsAbs(targetRel) {
				if strictScope {
					return nil, fmt.Errorf("%w: directory link %s escapes its captured scope", ErrUnsafePath, linkPath)
				}
				canonical, resolveErr := filepath.EvalSymlinks(candidate)
				if resolveErr != nil {
					return nil, fmt.Errorf("%w: resolve directory link %s: %w", ErrUnsafePath, linkPath, resolveErr)
				}
				targetRel, err = filepath.Rel(d.path, canonical)
				if err != nil || targetRel == ".." || strings.HasPrefix(targetRel, ".."+string(filepath.Separator)) || filepath.IsAbs(targetRel) {
					return nil, fmt.Errorf("%w: directory link %s escapes its captured scope", ErrUnsafePath, linkPath)
				}
			}
			target, err := d.openPath(targetRel, false, true, strictScope, hops+1, nil)
			if err != nil {
				return nil, fmt.Errorf("%w: directory link target %s: %w", ErrUnsafePath, linkPath, err)
			}
			if i < len(parts)-1 {
				resolvedRel, err := filepath.Rel(d.path, target.path)
				if err != nil {
					return nil, errors.Join(err, target.Close())
				}
				remaining := filepath.Join(append([]string{resolvedRel}, parts[i+1:]...)...)
				directory, err := d.openPath(remaining, false, true, strictScope, hops+1, nil)
				if closeErr := target.Close(); closeErr != nil {
					if directory != nil {
						_ = directory.Close()
					}
					return nil, errors.Join(err, closeErr)
				}
				return directory, err
			}
			return target, nil
		}
		if err != nil {
			return nil, err
		}
		_ = current.Close()
		current = next
		path = filepath.Join(path, name)
	}
	id, err := identityOf(current)
	if err != nil {
		return nil, err
	}
	result := &Dir{file: current, path: path, id: id}
	current = nil
	return result, nil
}
