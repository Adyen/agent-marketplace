package pipeline

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"

	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/packagegen"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

var ErrNoRegisterInstallation = errors.New("target.register.installation-unavailable: no recorded register installation")

type PreparedRegisterRetirement struct {
	preview       PlaceRetirementPreview
	stateDir      string
	binding       targetprofile.ApprovalBinding
	profileBytes  []byte
	reads         []dependencytxn.ReadAssertion
	installations []ownership.RegisterInstallation
	place         *PreparedPlaceRetirement
}

func (prepared PreparedRegisterRetirement) Preview() PlaceRetirementPreview {
	preview := prepared.preview
	preview.Remove = append([]string(nil), preview.Remove...)
	preview.Ceded = append([]string(nil), preview.Ceded...)
	preview.RemoveEntries = append([]string(nil), preview.RemoveEntries...)
	return preview
}

func PrepareRegisterRetirement(ctx context.Context, installationID string) (PreparedRegisterRetirement, error) {
	if !validPlaceInstallationID(installationID) {
		return PreparedRegisterRetirement{}, fmt.Errorf("target.register.installation-unavailable: invalid installation ID")
	}
	stateDir, err := dependencytxn.StateDir()
	if err != nil {
		return PreparedRegisterRetirement{}, err
	}
	stateRoot := filepath.Dir(stateDir)
	if err := dependencytxn.CheckPending(stateDir); err != nil {
		return PreparedRegisterRetirement{}, err
	}
	stateRootPin, err := openCanonicalPlaceSyncRoot(stateRoot)
	if err != nil {
		return PreparedRegisterRetirement{}, fmt.Errorf("target.place.installation-unavailable: open state root: %w", err)
	}
	defer func() { _ = stateRootPin.Close() }()
	rootPath, targetID, err := ownership.FindPlaceInstallation(ctx, stateRoot, func(root, target string) bool {
		return placeInstallationID(target, root, stateRoot) == installationID
	})
	if err != nil {
		return PreparedRegisterRetirement{}, fmt.Errorf("target.register.installation-unavailable: %w", err)
	}
	owner, snapshot, projection, err := registerRetirementSnapshot(rootPath, stateRoot)
	if err != nil {
		return PreparedRegisterRetirement{}, err
	}
	installations := retirementInstallations(projection, installationID)
	if len(installations) == 0 {
		return PreparedRegisterRetirement{}, ErrNoRegisterInstallation
	}
	ws, err := DiscoverWorkspace()
	if err != nil {
		return PreparedRegisterRetirement{}, err
	}
	approval, err := loadDeployedPlaceApproval(ctx, ws, targetID)
	if err != nil {
		return PreparedRegisterRetirement{}, fmt.Errorf("target.register.profile-unavailable: %w", err)
	}
	profile, err := targetprofile.Parse(approval.raw, approval.binding.Profile)
	if err != nil {
		return PreparedRegisterRetirement{}, err
	}
	for _, item := range installations {
		if item.InstallationID != installationID ||
			item.Binding.ProfileIdentity != approval.binding.Profile ||
			approval.binding.CanonicalRoot != rootPath ||
			approval.binding.CanonicalStateRoot != stateRoot ||
			approval.binding.Profile.TargetID != targetID {
			return PreparedRegisterRetirement{}, fmt.Errorf("target.register.retirement-authority-mismatch: selected approval does not match recorded installation")
		}
		_, localKind, _ := nameutil.SplitPlaceKind(item.Kind)
		kind, ok := profile.Kinds[localKind]
		if !ok || kind.Deliver != "register" {
			return PreparedRegisterRetirement{}, fmt.Errorf("target.register.profile-unavailable: recorded register kind is absent")
		}
	}
	if err := targetprofile.RequireApproval(approval.binding); err != nil {
		return PreparedRegisterRetirement{}, err
	}
	placeProjection, err := owner.PlaceFromSnapshot(snapshot)
	if err != nil {
		return PreparedRegisterRetirement{}, err
	}
	var place *PreparedPlaceRetirement
	if len(placeProjection.Packages)+len(placeProjection.Directories)+len(placeProjection.ProfileEntries) > 0 {
		preparedPlace, err := PreparePlaceRetirement(ctx, installationID)
		if err != nil {
			return PreparedRegisterRetirement{}, err
		}
		place = &preparedPlace
	}
	remove := make([]string, len(installations))
	for i, item := range installations {
		remove[i] = item.RegistrationID + " at " + item.Path
	}
	preview := PlaceRetirementPreview{
		InstallationID: installationID, TargetID: targetID, CanonicalRoot: rootPath, StateRoot: stateRoot,
		Remove: remove,
	}
	if place != nil {
		preview = place.Preview()
		preview.Remove = append(preview.Remove, remove...)
	}
	return PreparedRegisterRetirement{
		preview: preview, stateDir: stateDir, binding: approval.binding,
		profileBytes: append([]byte(nil), approval.raw...), reads: append([]dependencytxn.ReadAssertion(nil), approval.reads...),
		installations: installations, place: place,
	}, nil
}

func registerRetirementSnapshot(
	rootPath, stateRoot string,
) (*ownership.Store, ownership.StateSnapshot, ownership.RegisterProjection, error) {
	owner, err := ownership.Open(rootPath, ownership.WithStateRoot(stateRoot))
	if err != nil {
		return nil, ownership.StateSnapshot{}, ownership.RegisterProjection{}, err
	}
	snapshot, err := owner.SnapshotState()
	if err != nil {
		return nil, ownership.StateSnapshot{}, ownership.RegisterProjection{}, err
	}
	projection, err := owner.RegisterFromSnapshot(snapshot)
	if err != nil {
		return nil, ownership.StateSnapshot{}, ownership.RegisterProjection{}, err
	}
	return owner, snapshot, projection, nil
}

func CommitPreparedRegisterRetirement(ctx context.Context, prepared PreparedRegisterRetirement) error {
	current, err := PrepareRegisterRetirement(ctx, prepared.preview.InstallationID)
	if err != nil {
		return err
	}
	if current.stateDir != prepared.stateDir || !reflect.DeepEqual(current.binding, prepared.binding) ||
		!reflect.DeepEqual(current.installations, prepared.installations) ||
		!reflect.DeepEqual(current.preview, prepared.preview) ||
		!reflect.DeepEqual(current.reads, prepared.reads) {
		return fmt.Errorf("target.register.retirement-context-changed: recorded installation changed during confirmation")
	}
	if (current.place == nil) != (prepared.place == nil) {
		return fmt.Errorf("target.register.retirement-context-changed: place retirement content changed during confirmation")
	}
	if current.place != nil {
		if err := preflightMixedRegisterRetirement(ctx, current); err != nil {
			return err
		}
		if _, err := CommitPreparedPlaceRetirement(ctx, *prepared.place); err != nil {
			return err
		}
	}
	return packagegen.WithPackagesLock(ctx, func() error {
		owner, snapshot, projection, err := registerRetirementSnapshot(
			current.preview.CanonicalRoot, current.preview.StateRoot,
		)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(retirementInstallations(projection, current.preview.InstallationID), current.installations) {
			return fmt.Errorf("target.register.retirement-context-changed: register ownership changed under lock")
		}
		for _, item := range current.installations {
			next := ownership.RegisterProjection{Installations: removeRegisterInstallation(projection.Installations, item.RegistrationID)}
			ownershipFile, err := owner.PrepareRegister(snapshot, next)
			if err != nil {
				return err
			}
			intent, err := registerIntent(current.binding, current.profileBytes,
				item.MarketplaceID, item.RegistryID, item.Kind, item.Name, item.Binding,
				item.RegistrationID, "retire", item.Path, "", item.GenerationKey, "",
				ownershipFile, current.reads)
			if err != nil {
				return err
			}
			if err := dependencytxn.CommitRegister(ctx, current.stateDir, intent); err != nil {
				return err
			}
			snapshot, err = owner.SnapshotState()
			if err != nil {
				return err
			}
			projection, err = owner.RegisterFromSnapshot(snapshot)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func preflightMixedRegisterRetirement(ctx context.Context, current PreparedRegisterRetirement) error {
	owner, snapshot, projection, err := registerRetirementSnapshot(
		current.preview.CanonicalRoot, current.preview.StateRoot,
	)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(retirementInstallations(projection, current.preview.InstallationID), current.installations) {
		return fmt.Errorf("target.register.retirement-context-changed: register ownership changed before inventory preflight")
	}
	ownershipFile, err := owner.PrepareRegister(snapshot, projection)
	if err != nil {
		return err
	}
	for _, item := range current.installations {
		intent, err := registerIntent(current.binding, current.profileBytes,
			item.MarketplaceID, item.RegistryID, item.Kind, item.Name, item.Binding,
			item.RegistrationID, "verify", item.Path, item.Path, item.GenerationKey, item.GenerationKey,
			ownershipFile, current.reads)
		if err != nil {
			return err
		}
		if err := dependencytxn.CommitRegister(ctx, current.stateDir, intent); err != nil {
			return err
		}
	}
	return nil
}

func retirementInstallations(
	projection ownership.RegisterProjection, id string,
) []ownership.RegisterInstallation {
	var result []ownership.RegisterInstallation
	for _, item := range projection.Installations {
		if item.InstallationID == id {
			result = append(result, item)
		}
	}
	return result
}
