package fsboundary

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

type directoryCreations struct {
	entries []createdDirectory
}

type createdDirectory struct {
	parent *os.File
	pin    *os.File
	name   string
	id     Identity
}

func (c *directoryCreations) create(parent *os.File, name string, openCreated func(*os.File, string) (*os.File, error)) (*os.File, error) {
	// Acquire the cleanup parent before mutating the directory.
	retained, err := openComponent(parent, ".")
	if err != nil {
		return nil, fmt.Errorf("retain cleanup parent: %w", err)
	}
	pin, err := createDirectoryAt(retained, name, 0o755)
	if err != nil {
		closeErr := retained.Close()
		if errors.Is(err, fs.ErrExist) && closeErr == nil {
			return nil, err
		}
		return nil, errors.Join(err, closeErr)
	}
	id, err := identityOf(pin)
	if err != nil {
		return nil, errors.Join(err, discardUnidentifiedDirectory(pin), pin.Close(), retained.Close())
	}
	entry := createdDirectory{parent: retained, pin: pin, name: name, id: id}
	next, err := openCreated(pin, ".")
	if err != nil {
		return nil, errors.Join(err, entry.finish(true))
	}
	c.entries = append(c.entries, entry)
	return next, nil
}

func (c *directoryCreations) finish(remove bool) (err error) {
	if c == nil {
		return nil
	}
	for i := len(c.entries) - 1; i >= 0; i-- {
		entry := c.entries[i]
		err = errors.Join(err, entry.finish(remove))
	}
	c.entries = nil
	return err
}

func (entry createdDirectory) finish(remove bool) (err error) {
	if remove {
		if removeErr := removeCreatedDirectoryAt(entry.parent, entry.name, entry.id); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			err = fmt.Errorf("clean up output directory %s: %w", filepath.Join(entry.parent.Name(), entry.name), removeErr)
		}
	}
	return errors.Join(err, entry.pin.Close(), entry.parent.Close())
}
