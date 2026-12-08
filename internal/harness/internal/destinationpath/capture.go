package destinationpath

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
)

// CaptureDestinationPath opens or creates a destination under its authorized
// repository or machine root, without routing Windows writes through aliases.
func CaptureDestinationPath(machineScope bool, repoRoot, homeDir, root, sub string, create bool) (*fsboundary.Dir, error) {
	scope := repoRoot
	windows := runtime.GOOS == "windows"
	if machineScope && windows && sameAuthoredPath(homeDir, root) {
		// If the destination is also the supplied scope, capture its parent
		// instead. Opening the scope itself could canonicalize an alias
		// before the no-follow walk can inspect the authored root.
		scope = filepath.Dir(filepath.Clean(root))
	} else if machineScope {
		if canonicalHome, err := filepath.EvalSymlinks(homeDir); err == nil {
			if rel, err := filepath.Rel(homeDir, root); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
				root = filepath.Join(canonicalHome, rel)
			}
			homeDir = canonicalHome
		}
		// On Windows leave the authored root intact: the handle-relative
		// walk below refuses symlinks and other reparse points.
		if !windows {
			if info, err := os.Lstat(root); err == nil && info.Mode()&os.ModeSymlink != 0 {
				canonical, err := filepath.EvalSymlinks(root)
				if err != nil {
					return nil, fmt.Errorf("%w: resolve machine harness alias %s: %w", fsboundary.ErrUnsafePath, root, err)
				}
				root = canonical
			}
		}
		scope = homeDir
		if rel, err := filepath.Rel(homeDir, root); err == nil && (rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel)) {
			scope = filepath.Dir(root)
		}
	}
	if scope == "" {
		scope = "."
	}
	absolute, err := filepath.Abs(scope)
	if err != nil {
		return nil, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	base, err := fsboundary.OpenDir(absolute)
	for create && machineScope && errors.Is(err, fs.ErrNotExist) && filepath.Dir(absolute) != absolute {
		absolute = filepath.Dir(absolute)
		base, err = fsboundary.OpenDir(absolute)
	}
	if !create && errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: capture destination scope: %w", fsboundary.ErrUnsafePath, err)
	}
	defer func() { _ = base.Close() }()
	rel, err := filepath.Rel(absolute, root)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		rel, err = filepath.Rel(base.Path(), root)
	}
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return nil, fmt.Errorf("%w: harness root %s escapes its authorized scope %s", fsboundary.ErrUnsafePath, root, base.Path())
	}
	var directory *fsboundary.Dir
	if create {
		directory, err = base.EnsureRoot(rel)
	} else {
		directory, err = base.OpenRoot(rel)
	}
	if !create && errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fsboundary.ErrUnsafePath) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = directory.Close() }()
	var child *fsboundary.Dir
	if create {
		child, err = directory.EnsurePath(sub)
	} else {
		child, err = directory.OpenPath(sub)
	}
	if !create && errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return child, nil
}

// sameAuthoredPath compares absolute spellings without following links.
func sameAuthoredPath(a, b string) bool {
	a, errA := filepath.Abs(a)
	b, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return false
	}
	rel, err := filepath.Rel(a, b)
	return err == nil && rel == "."
}
