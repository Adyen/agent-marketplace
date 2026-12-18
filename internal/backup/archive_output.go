package backup

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
)

func withArchiveOutput(path string, write func(*os.File) error) (err error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	selected := filepath.Dir(absolute)
	parent, err := fsboundary.OpenDir(selected)
	for errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fsboundary.ErrUnsafePath) && selected != filepath.Dir(selected) {
		selected = filepath.Dir(selected)
		parent, err = fsboundary.OpenDir(selected)
	}
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := parent.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	slog.Debug("Backup namespace parent selected", "path", selected, "phase", "backup-namespace-parent")
	if err := verifyArchiveParent(parent, selected); err != nil {
		return err
	}
	if selected != filepath.Dir(absolute) {
		relative, err := filepath.Rel(selected, filepath.Dir(absolute))
		if err != nil {
			return err
		}
		prepared, err := parent.EnsurePath(relative)
		if err != nil {
			return err
		}
		previous := parent
		parent = prepared
		if closeErr := previous.Close(); closeErr != nil {
			return closeErr
		}
	}
	return writeCapturedArchiveOutput(parent, absolute, write)
}

func writeCapturedArchiveOutput(parent *fsboundary.Dir, path string, write func(*os.File) error) (err error) {
	if err := verifyArchiveParent(parent, filepath.Dir(path)); err != nil {
		return err
	}
	native, err := parent.NativeRoot()
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := native.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	name := filepath.Base(path)
	file, err := native.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	var created fsboundary.Identity
	createdKnown := false
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			if err != nil {
				err = errors.Join(err, closeErr)
			} else {
				err = closeErr
			}
		}
		if err != nil {
			current, statErr := parent.LeafIdentity(name)
			if statErr == nil && createdKnown && created.SameObject(current) {
				// Roll back only our archive name. Unlike ordinary output removal,
				// this must leave any other hard link to the same file intact.
				if removeErr := native.Remove(name); removeErr != nil {
					err = errors.Join(err, removeErr)
				}
			} else if statErr != nil && !os.IsNotExist(statErr) {
				err = errors.Join(err, statErr)
			}
		}
	}()
	created, err = fsboundary.FileIdentity(file)
	if err != nil {
		return err
	}
	createdKnown = true
	if err := write(file); err != nil {
		return err
	}
	identity, err := fsboundary.FileIdentity(file)
	if err != nil {
		return err
	}
	if !identity.Mode.IsRegular() || identity.Links != 1 {
		return fsboundary.ErrUnsafeFile
	}
	currentID, err := parent.LeafIdentity(name)
	if err != nil {
		return errors.Join(fsboundary.ErrGenerationConflict, err)
	}
	if !identity.SameState(currentID) {
		return fsboundary.ErrGenerationConflict
	}
	return verifyArchiveParent(parent, filepath.Dir(path))
}

func verifyArchiveParent(parent *fsboundary.Dir, path string) error {
	fresh, err := fsboundary.OpenDir(path)
	if err != nil {
		return errors.Join(fsboundary.ErrGenerationConflict, err)
	}
	unchanged := fresh.Identity().SameObject(parent.Identity())
	if closeErr := fresh.Close(); closeErr != nil {
		return closeErr
	}
	if !unchanged {
		return fsboundary.ErrGenerationConflict
	}
	return nil
}
