package backup

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
)

func readBackupSourceMetadata(root *fsboundary.Dir, rel string) (info fs.FileInfo, identity fsboundary.Identity, link string, err error) {
	rel = filepath.Clean(rel)
	if filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, identity, "", fsboundary.ErrUnsafePath
	}
	if rel == "." {
		info, err = root.Stat()
		return info, root.Identity(), "", err
	}
	parent := root
	if parentRel := filepath.Dir(rel); parentRel != "." {
		parent, err = root.OpenPath(parentRel)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, identity, "", nil
		}
		if err != nil {
			return nil, identity, "", err
		}
		defer func() { err = errors.Join(err, parent.Close()) }()
	}
	name := filepath.Base(rel)
	info, identity, err = parent.LeafMetadata(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, identity, "", nil
	}
	if err != nil {
		return nil, identity, "", err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		native, err := parent.NativeRoot()
		if err != nil {
			return nil, identity, "", err
		}
		defer func() { err = errors.Join(err, native.Close()) }()
		link, err = native.Readlink(name)
		if err != nil {
			return nil, identity, "", errors.Join(fsboundary.ErrGenerationConflict, err)
		}
		after, err := parent.LeafIdentity(name)
		if err != nil || !identity.SameState(after) {
			return nil, identity, "", errors.Join(fsboundary.ErrGenerationConflict, err)
		}
	}
	return info, identity, link, nil
}
