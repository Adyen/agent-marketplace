package materialize

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
)

// portableModes selects the permissions a portable digest records for an entry.
type portableModes func(mode fs.FileMode) fs.FileMode

// exactPortableModes records every permission bit. Manifests written before
// gitPortableModes hold these digests.
func exactPortableModes(mode fs.FileMode) fs.FileMode { return mode.Perm() }

// gitPortableModes records only what Git restores on checkout: whether a file
// is executable. The remaining bits follow the umask of whoever clones the
// repository or switches branches, so they say nothing about a local edit.
func gitPortableModes(mode fs.FileMode) fs.FileMode {
	switch {
	case mode&fs.ModeSymlink != 0:
		return mode.Perm()
	case mode.IsDir() || mode&0o100 != 0:
		return 0o755
	default:
		return 0o644
	}
}

// portableDigestReader digests one existing output under a permission policy.
type portableDigestReader func(portableModes) (string, error)

func portableOutputDigest(path string) portableDigestReader {
	return func(modes portableModes) (string, error) { return portablePathDigestWith(path, modes) }
}

func portableEntryDigest(root *fsboundary.Dir, name string) portableDigestReader {
	return func(modes portableModes) (string, error) {
		h := sha256.New()
		if err := writePortableDigestEntry(h, root, name, "", modes); err != nil {
			return "", err
		}
		return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
	}
}

func portableBytesDigest(data []byte, mode fs.FileMode) portableDigestReader {
	return func(modes portableModes) (string, error) { return portableBytesDigestWith(data, mode, modes), nil }
}

func portableBytesDigestWith(data []byte, mode fs.FileMode, modes portableModes) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "file\x00\x00%#o\x00%d\x00", modes(mode), len(data))
	_, _ = h.Write(data)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// portableDigestRecorded reports whether a recorded digest still describes the
// current output. The exact digest is read only when the first one differs.
func portableDigestRecorded(recorded string, current portableDigestReader) (bool, error) {
	if recorded == "" {
		return false, nil
	}
	for _, modes := range []portableModes{gitPortableModes, exactPortableModes} {
		digest, err := current(modes)
		if err != nil {
			return false, err
		}
		if digest == recorded {
			return true, nil
		}
	}
	return false, nil
}

func writePortableDigestEntry(h io.Writer, root *fsboundary.Dir, name, rel string, modes portableModes) (err error) {
	native, err := root.NativeRoot()
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := native.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	return writePortableDigestEntryWithRoot(h, root, native, name, rel, modes)
}

func writePortableDigestEntryWithRoot(h io.Writer, root *fsboundary.Dir, native *os.Root, name, rel string, modes portableModes) (err error) {
	info, err := native.Lstat(name)
	if err != nil {
		return err
	}
	before, err := fsboundary.FileInfoIdentity(info)
	if err != nil {
		return err
	}
	writeHeader := func(kind string) error {
		_, err := fmt.Fprintf(h, "%s\x00%s\x00%#o\x00", kind, filepath.ToSlash(rel), modes(before.Mode))
		return err
	}
	switch {
	case before.Mode.IsRegular():
		return writePortableRegularDigestAt(h, root, name, rel, info, modes)
	case before.Mode.IsDir():
		directory, openErr := root.OpenPath(name)
		if openErr != nil {
			return openErr
		}
		defer func() {
			if closeErr := directory.Close(); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
		}()
		if !directory.Identity().SameState(before) {
			return fmt.Errorf("%w: portable directory changed before enumeration", fsboundary.ErrGenerationConflict)
		}
		childRoot, openErr := directory.NativeRoot()
		if openErr != nil {
			return openErr
		}
		defer func() {
			if closeErr := childRoot.Close(); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
		}()
		file, openErr := childRoot.Open(".")
		if openErr != nil {
			return openErr
		}
		if err := writeHeader("dir"); err != nil {
			return errors.Join(err, file.Close())
		}
		entries, readErr := file.ReadDir(-1)
		closeErr := file.Close()
		if readErr != nil || closeErr != nil {
			return errors.Join(readErr, closeErr)
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, entry := range entries {
			if err := writePortableDigestEntryWithRoot(h, directory, childRoot, entry.Name(), filepath.Join(rel, entry.Name()), modes); err != nil {
				return err
			}
		}
		after, statErr := childRoot.Stat(".")
		if statErr != nil {
			return statErr
		}
		identity, statErr := fsboundary.FileInfoIdentity(after)
		if statErr != nil {
			return statErr
		}
		if !identity.SameState(before) {
			return fmt.Errorf("%w: portable directory changed while digesting", fsboundary.ErrGenerationConflict)
		}
	case before.Mode&os.ModeSymlink != 0:
		if err := writeHeader("symlink"); err != nil {
			return err
		}
		target, readErr := native.Readlink(name)
		if readErr != nil {
			return readErr
		}
		if _, err := fmt.Fprintf(h, "%d\x00%s", len(target), target); err != nil {
			return err
		}
	default:
		if err := writeHeader("other"); err != nil {
			return err
		}
	}
	after, err := native.Lstat(name)
	if err != nil {
		return fmt.Errorf("%w: portable entry disappeared after digest: %w", fsboundary.ErrGenerationConflict, err)
	}
	identity, err := fsboundary.FileInfoIdentity(after)
	if err != nil {
		return err
	}
	if !identity.SameState(before) {
		return fmt.Errorf("%w: portable entry changed after digest", fsboundary.ErrGenerationConflict)
	}
	return nil
}
