//go:build unix

package ownership

import (
	"fmt"
	"path/filepath"
	"sort"
	"time"

	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

type RegisterInstallation struct {
	InstallationID string                `json:"installation_id"`
	RegistrationID string                `json:"registration_id"`
	MarketplaceID  string                `json:"marketplace_id"`
	RegistryID     string                `json:"registry_id"`
	Kind           string                `json:"kind"`
	Name           string                `json:"name"`
	Binding        targetprofile.Binding `json:"binding"`
	GenerationKey  string                `json:"generation_key"`
	Path           string                `json:"path"`
}

type RegisterProjection struct {
	Installations []RegisterInstallation
}

func (s *Store) RegisterFromSnapshot(snapshot StateSnapshot) (RegisterProjection, error) {
	if snapshot.rootKey != s.rootKey {
		return RegisterProjection{}, ErrStateRootMismatch
	}
	if snapshot.record == nil {
		return RegisterProjection{}, nil
	}
	return RegisterProjection{
		Installations: append([]RegisterInstallation(nil), snapshot.record.RegisterPackages...),
	}, nil
}

func (s *Store) PrepareRegister(snapshot StateSnapshot, next RegisterProjection) (dependencytxn.DesiredFile, error) {
	if snapshot.rootKey != s.rootKey {
		return dependencytxn.DesiredFile{}, ErrStateRootMismatch
	}
	if err := validateRegisterInstallations(next.Installations); err != nil {
		return dependencytxn.DesiredFile{}, fmt.Errorf("%w: invalid register projection: %v", ErrUnsafeStateValue, err)
	}
	current := &Record{
		Version: stateVersion, CanonicalRoot: s.canonicalRoot, RootKey: s.rootKey,
		Files: map[string]FileState{},
	}
	base := uint64(0)
	if snapshot.record != nil {
		current = cloneRecord(snapshot.record)
		base = current.Generation
	}
	current.Generation = base + 1
	current.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
	current.RegisterPackages = append([]RegisterInstallation(nil), next.Installations...)
	sort.Slice(current.RegisterPackages, func(i, j int) bool {
		if current.RegisterPackages[i].InstallationID != current.RegisterPackages[j].InstallationID {
			return current.RegisterPackages[i].InstallationID < current.RegisterPackages[j].InstallationID
		}
		return current.RegisterPackages[i].RegistrationID < current.RegisterPackages[j].RegistrationID
	})
	if err := validateRecord(current, s.canonicalRoot, s.rootKey); err != nil {
		return dependencytxn.DesiredFile{}, fmt.Errorf("%w: %v", ErrUnsafeStateValue, err)
	}
	return s.desiredStateFile(snapshot, current)
}

func validateRegisterInstallations(installations []RegisterInstallation) error {
	seen := make(map[string]bool, len(installations))
	for _, installation := range installations {
		targetID, _, scoped := nameutil.SplitPlaceKind(installation.Kind)
		key := installation.InstallationID + "\x00" + installation.RegistrationID
		if !canonicalPlaceHash(installation.InstallationID) || !canonicalPlaceHash(installation.GenerationKey) ||
			!scoped || installation.MarketplaceID == "" || installation.RegistryID == "" ||
			!nameutil.IsPlacePackageName(installation.Name) ||
			!filepath.IsAbs(installation.Path) || filepath.Clean(installation.Path) != installation.Path ||
			filepath.Base(installation.Path) != installation.GenerationKey ||
			filepath.Base(filepath.Dir(installation.Path)) != "packages" {
			return fmt.Errorf("invalid installation identity or generation path")
		}
		if err := targetprofile.ValidateRegistrationID(installation.RegistrationID); err != nil {
			return err
		}
		if err := installation.Binding.ValidateFor(installation.Kind, installation.Binding.PackageContentDigest); err != nil ||
			installation.Binding.ProfileIdentity.TargetID != targetID {
			return fmt.Errorf("invalid installation profile binding")
		}
		if seen[key] {
			return fmt.Errorf("duplicate installation ID and registration ID")
		}
		seen[key] = true
	}
	return nil
}
