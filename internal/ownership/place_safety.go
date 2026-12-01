package ownership

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
)

// PlaceSafetyBackupOption wires ownership-backed safety snapshots into place transactions.
func PlaceSafetyBackupOption() dependencytxn.Option {
	return dependencytxn.WithPlaceSafetyBackups(dependencytxn.PlaceSafetyBackups{
		WithRoot: withPlaceSafetyRoot,
	})
}

func withPlaceSafetyRoot(ctx context.Context, backup dependencytxn.PlaceSafetyBackup, fn func(dependencytxn.PlaceSafetyBackups) error) error {
	store, err := openPlaceSafetyStore(backup)
	if err != nil {
		return err
	}
	return store.WithWriteSessionContext(ctx, "place-safety-backup", func() error {
		if err := store.verifyPlaceSafetyRoot(backup.RootIdentity); err != nil {
			return err
		}
		return fn(dependencytxn.PlaceSafetyBackups{
			Prepare:   store.preparePlaceSafetyBackup,
			Published: store.publishPlaceSafetyBackup,
			Retain:    store.retainPlaceSafetyBackup,
			Abandon:   store.abandonPlaceSafetyBackup,
		})
	})
}

func openPlaceSafetyStore(backup dependencytxn.PlaceSafetyBackup) (*Store, error) {
	if !filepath.IsAbs(backup.Root) || filepath.Clean(backup.Root) != backup.Root ||
		!filepath.IsAbs(backup.StateRoot) || filepath.Clean(backup.StateRoot) != backup.StateRoot ||
		!backup.RootIdentity.Mode.IsDir() || backup.RootIdentity.Inode == 0 ||
		!validPlaceSafetyID(backup.ID) {
		return nil, fsboundary.ErrUnsafePath
	}
	store, err := Open(backup.Root, WithStateRoot(backup.StateRoot))
	if err != nil {
		return nil, err
	}
	if store.canonicalRoot != backup.Root || store.canonicalStateRoot != backup.StateRoot {
		return nil, fsboundary.ErrUnsafePath
	}
	return store, nil
}

func (s *Store) verifyPlaceSafetyRoot(expected fsboundary.Identity) error {
	root, err := fsboundary.OpenDir(s.canonicalRoot)
	if err != nil {
		return err
	}
	if !root.Identity().SameObject(expected) {
		return errors.Join(fsboundary.ErrGenerationConflict, root.Close())
	}
	err = s.bindRootIdentity(root.Identity())
	return errors.Join(err, root.Close())
}

func (s *Store) validatePlaceSafetyBackup(backup dependencytxn.PlaceSafetyBackup, raw []byte) (string, bool, error) {
	if backup.Root != s.canonicalRoot || backup.StateRoot != s.canonicalStateRoot {
		return "", false, fsboundary.ErrUnsafePath
	}
	if err := validateEntryPath(backup.Path); err != nil {
		return "", false, err
	}
	absFile := filepath.Join(s.canonicalRoot, filepath.FromSlash(backup.Path))
	if err := s.ensureUnderRoot(absFile); err != nil {
		return "", false, err
	}
	if backup.Expected.Exists {
		if backup.Expected.Digest != dependencytxn.Digest(raw) {
			return "", false, dependencytxn.ErrGenerationConflict
		}
	} else if backup.Expected.Digest != "" || len(raw) != 0 {
		return "", false, dependencytxn.ErrGenerationConflict
	}
	return absFile, !backup.Expected.Exists, nil
}

func (s *Store) verifyRetainedPlaceBackup(backup RetainedBackup) error {
	parent, err := s.captureStateDirectory(backup.relative)
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	if !parent.Identity().SameObject(backup.observed.parent) {
		return fsboundary.ErrGenerationConflict
	}
	metaName := filepath.Base(metaPathFor(backup.Path))
	data, exists, pin, err := readObservedMetadataFile(parent, metaName)
	if err != nil {
		return err
	}
	if !exists || !pin.file.SameState(backup.manifestObserved.file) ||
		!backupManifestBytesMatch(data, backup.Manifest) {
		return fsboundary.ErrGenerationConflict
	}
	return s.verifyStateDirectory(parent, backup.relative)
}

func (store *Store) preparePlaceSafetyBackup(backup dependencytxn.PlaceSafetyBackup, raw []byte) error {
	return store.withMutation("place-safety-backup", func() error {
		if err := store.verifyPlaceSafetyRoot(backup.RootIdentity); err != nil {
			return err
		}
		absFile, priorAbsent, err := store.validatePlaceSafetyBackup(backup, raw)
		if err != nil {
			return err
		}
		if found, err := store.matchingPlaceSafetyBackupByExpected(backup); err != nil {
			return err
		} else if found != nil {
			return nil
		}
		if err := store.prepareStateDirectory(filepath.Join(ownershipDirName, store.rootKey)); err != nil {
			return err
		}
		generation := uint64(0)
		if current, loadErr := store.Load(); loadErr == nil && current != nil {
			generation = current.Generation
		}
		_, _, _, _, err = store.writeSafetyBackupSnapshot(
			backup.Path, absFile, generation, placeBackupPendingReason, nil, raw, priorAbsent, backup.ID,
		)
		return err
	})
}

func (store *Store) publishPlaceSafetyBackup(backup dependencytxn.PlaceSafetyBackup) error {
	return store.withMutation("place-safety-backup", func() error {
		if err := store.verifyPlaceSafetyRoot(backup.RootIdentity); err != nil {
			return err
		}
		retained, err := store.matchingPlaceSafetyBackupByExpected(backup)
		if err != nil {
			return fmt.Errorf("find place safety snapshot: %w", err)
		}
		if retained == nil {
			retained, err = store.matchingRetainedPlacePreimage(backup)
			if err != nil {
				return fmt.Errorf("find retained place preimage: %w", err)
			}
			if retained == nil {
				return fsboundary.ErrGenerationConflict
			}
			return nil
		}
		return nil
	})
}

func (store *Store) retainPlaceSafetyBackup(backup dependencytxn.PlaceSafetyBackup) error {
	return store.withMutation("place-safety-backup", func() error {
		if err := store.verifyPlaceSafetyRoot(backup.RootIdentity); err != nil {
			return err
		}
		retained, err := store.matchingPlaceSafetyBackupByExpected(backup)
		if err != nil {
			return err
		}
		if retained == nil {
			return nil
		}
		if retained.Manifest.Reason == placeBackupPendingReason {
			if err := store.promotePlaceSafetyBackup(*retained); err != nil {
				return fmt.Errorf("promote place safety snapshot: %w", err)
			}
		}
		if err := store.pruneSafetyBackups(store.SafetyBackupDir(backup.Path), backup.Path); err != nil {
			slog.Warn("could not prune retained safety backups after place publication",
				"root_key", store.rootKey, "file", backup.Path, "err", err)
		}
		return nil
	})
}

func (s *Store) matchingPlaceSafetyBackupByExpected(backup dependencytxn.PlaceSafetyBackup) (*RetainedBackup, error) {
	retained, err := s.safetyBackups(backup.Path, safetyBackupSelection{placeID: backup.ID})
	if err != nil {
		return nil, err
	}
	return s.matchPlaceSafetyCandidates(backup, retained)
}

func (s *Store) matchPlaceSafetyCandidates(
	backup dependencytxn.PlaceSafetyBackup,
	retained []RetainedBackup,
) (*RetainedBackup, error) {
	var match *RetainedBackup
	for i := range retained {
		candidate := retained[i]
		if candidate.Manifest.Version == 0 {
			continue
		}
		id, ok := placeSafetyBackupID(candidate.name)
		if !ok || id != backup.ID {
			continue
		}
		if match != nil || candidate.Manifest.CanonicalRoot != backup.Root ||
			candidate.Manifest.PriorAbsent != !backup.Expected.Exists ||
			candidate.Manifest.PriorDigest != placeSafetyPriorDigest(backup.Expected) ||
			candidate.Manifest.Reason != placeBackupPendingReason && candidate.Manifest.Reason != ReasonSync {
			return nil, fsboundary.ErrGenerationConflict
		}
		if err := s.verifyRetainedPlaceBackup(candidate); err != nil {
			return nil, err
		}
		raw, err := candidate.RawBytes()
		if err != nil {
			return nil, err
		}
		if int64(len(raw)) != candidate.Manifest.PriorSize ||
			backup.Expected.Exists && dependencytxn.Digest(raw) != backup.Expected.Digest ||
			!backup.Expected.Exists && len(raw) != 0 {
			return nil, fsboundary.ErrGenerationConflict
		}
		match = &candidate
	}
	return match, nil
}

func (s *Store) matchingRetainedPlacePreimage(backup dependencytxn.PlaceSafetyBackup) (*RetainedBackup, error) {
	retained, err := s.safetyBackups(backup.Path, safetyBackupSelection{historical: true})
	if err != nil {
		return nil, err
	}
	for i := range retained {
		candidate := retained[i]
		if candidate.Manifest.Reason != ReasonSync || candidate.Manifest.CanonicalRoot != backup.Root ||
			candidate.Manifest.File != backup.Path || candidate.Manifest.PriorAbsent != !backup.Expected.Exists ||
			candidate.Manifest.PriorDigest != placeSafetyPriorDigest(backup.Expected) {
			continue
		}
		if err := s.verifyRetainedPlaceBackup(candidate); err != nil {
			return nil, err
		}
		raw, err := candidate.RawBytes()
		if err != nil {
			return nil, err
		}
		if int64(len(raw)) != candidate.Manifest.PriorSize ||
			backup.Expected.Exists && dependencytxn.Digest(raw) != backup.Expected.Digest ||
			!backup.Expected.Exists && len(raw) != 0 {
			continue
		}
		return &candidate, nil
	}
	return nil, nil
}

func placeSafetyPriorDigest(expected dependencytxn.Generation) string {
	if !expected.Exists {
		return ""
	}
	return "sha256:" + expected.Digest
}

func (s *Store) promotePlaceSafetyBackup(backup RetainedBackup) error {
	parent, err := s.captureStateDirectory(backup.relative)
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	metaName := filepath.Base(metaPathFor(backup.Path))
	validate := func() error {
		if err := s.verifyStateDirectory(parent, backup.relative); err != nil {
			return err
		}
		payload, exists, err := captureSafetyPayload(parent, backup.name)
		if err != nil {
			return err
		}
		if !exists || !payload.file.SameState(backup.observed.file) {
			return fsboundary.ErrGenerationConflict
		}
		data, exists, pin, err := readObservedMetadataFile(parent, metaName)
		if err != nil {
			return err
		}
		if !exists || !pin.file.SameState(backup.manifestObserved.file) ||
			!backupManifestBytesMatch(data, backup.Manifest) {
			return fsboundary.ErrGenerationConflict
		}
		return nil
	}
	if err := validate(); err != nil {
		return err
	}
	manifest := backup.Manifest
	manifest.Reason = ReasonSync
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	_, _, err = writeObservedMetadataFile(parent, metaName, append(data, '\n'), validate)
	return err
}

func (store *Store) abandonPlaceSafetyBackup(backup dependencytxn.PlaceSafetyBackup) error {
	return store.withMutation("place-safety-backup", func() error {
		if err := store.verifyPlaceSafetyRoot(backup.RootIdentity); err != nil {
			return err
		}
		retained, err := store.safetyBackups(backup.Path, safetyBackupSelection{
			placeID: backup.ID, includeUnmanifested: true,
		})
		if err != nil {
			return err
		}
		complete, err := store.matchPlaceSafetyCandidates(backup, retained)
		if err != nil {
			return err
		}
		if complete != nil && complete.Manifest.Reason == placeBackupPendingReason {
			attempt := &safetyAttempt{
				relative: complete.relative, parent: complete.observed.parent,
				members: []safetyLeafRemoval{
					{name: complete.name, identity: complete.observed.file, exists: true},
					{name: filepath.Base(metaPathFor(complete.Path)), identity: complete.manifestObserved.file, exists: true},
				},
			}
			if err := store.removeSafetyAttempt(attempt); err != nil {
				return err
			}
		}
		for _, orphan := range retained {
			if orphan.Manifest.Version != 0 || orphan.observed.file.Size > dependencytxn.PlaceFileLimit {
				continue
			}
			raw, err := orphan.RawBytes()
			if err != nil {
				return err
			}
			matches := backup.Expected.Exists && dependencytxn.Digest(raw) == backup.Expected.Digest ||
				!backup.Expected.Exists && len(raw) == 0
			if !matches {
				continue
			}
			attempt := &safetyAttempt{
				relative: orphan.relative, parent: orphan.observed.parent,
				members: []safetyLeafRemoval{
					{name: filepath.Base(metaPathFor(orphan.Path)), exists: false},
					{name: orphan.name, identity: orphan.observed.file, exists: true},
				},
			}
			if err := store.removeSafetyAttempt(attempt); err != nil {
				return err
			}
		}
		return nil
	})
}

func backupManifestBytesMatch(data []byte, manifest BackupManifest) bool {
	expected, err := json.MarshalIndent(manifest, "", "  ")
	return err == nil && bytes.Equal(data, append(expected, '\n'))
}
