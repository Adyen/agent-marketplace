package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/packagegen"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

type plannedRegisterPackage struct {
	registrationID string
	kind           string
	name           string
	resolved       marketplace.ResolvedPlacePackage
	input          packagegen.RegisterInput
	generation     packagegen.Generation
}

func RegisterInstallationID(binding targetprofile.ApprovalBinding) string {
	return PlaceInstallationID(binding)
}

func syncRegisterUpserts(
	ctx context.Context,
	binding targetprofile.ApprovalBinding,
	profileBytes []byte,
	environment targetprofile.ApprovalEnvironment,
	packages []marketplace.ResolvedPlacePackage,
	pruneDeselected bool,
	reads []dependencytxn.ReadAssertion,
) error {
	if len(packages) == 0 && !pruneDeselected {
		return nil
	}
	profile, err := targetprofile.Parse(profileBytes, binding.Profile)
	if err != nil {
		return err
	}
	stateDir, err := dependencytxn.StateDir()
	if err != nil {
		return err
	}
	owner, err := ownership.Open(binding.CanonicalRoot, ownership.WithStateRoot(binding.CanonicalStateRoot))
	if err != nil {
		return err
	}
	return packagegen.WithPackagesLock(ctx, func() error {
		if err := dependencytxn.CheckPending(stateDir); err != nil {
			return err
		}
		if err := checkCurrentPlaceApproval(binding, profile, environment, nil); err != nil {
			return err
		}
		snapshot, err := owner.SnapshotState()
		if err != nil {
			return err
		}
		projection, err := owner.RegisterFromSnapshot(snapshot)
		if err != nil {
			return err
		}
		current := append([]ownership.RegisterInstallation(nil), projection.Installations...)
		desired := make(map[string]plannedRegisterPackage, len(packages))
		for _, resolved := range packages {
			targetID, localKind, scoped := nameutil.SplitPlaceKind(resolved.Pin.Kind)
			if !scoped || targetID != binding.Profile.TargetID {
				return fmt.Errorf("target.register.package-invalid: package kind does not match approved target")
			}
			kindProfile, ok := profile.Kinds[localKind]
			if !ok || kindProfile.Deliver != "register" || kindProfile.Identity == nil {
				return fmt.Errorf("target.register.package-invalid: package kind is not register-delivered")
			}
			upsert, err := planPlaceUpsert(binding, profile, binding.CanonicalStateRoot, resolved)
			if err != nil {
				return err
			}
			registrationID, err := targetprofile.ParseRegisterIdentity(*kindProfile.Identity, resolved.Files)
			if err != nil {
				return err
			}
			input := packagegen.RegisterInput{
				Binding: upsert.owner.Binding, RegistrationID: registrationID, Files: resolved.Files,
			}
			generation, err := packagegen.PlanRegister(input)
			if err != nil {
				return err
			}
			if _, duplicate := desired[registrationID]; duplicate {
				return fmt.Errorf("target.register.duplicate-id: selected packages share a registration ID")
			}
			desired[registrationID] = plannedRegisterPackage{
				registrationID: registrationID, kind: resolved.Pin.Kind, name: resolved.Pin.Name,
				resolved: resolved, input: input, generation: generation,
			}
		}
		ids := make([]string, 0, len(desired))
		for id := range desired {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			if err := ctx.Err(); err != nil {
				return err
			}
			item := desired[id]
			var previous *ownership.RegisterInstallation
			for i := range current {
				if current[i].RegistrationID == id {
					copy := current[i]
					previous = &copy
					break
				}
			}
			if previous != nil && (previous.InstallationID != RegisterInstallationID(binding) ||
				previous.Binding.ProfileIdentity != binding.Profile ||
				previous.MarketplaceID != item.resolved.Entry.InstanceID ||
				previous.RegistryID != string(item.resolved.Pin.RegistryID) ||
				previous.Kind != item.kind || previous.Name != item.name) {
				return fmt.Errorf("target.register.unowned-collision: registration ID belongs to another package coordinate")
			}
			published, err := packagegen.PublishRegisterUnderPackagesLock(item.input)
			if err != nil || published != item.generation {
				if err != nil {
					return err
				}
				return fmt.Errorf("target.register.generation-changed: package generation changed during publication")
			}
			next := ownership.RegisterInstallation{
				InstallationID: RegisterInstallationID(binding), RegistrationID: id,
				MarketplaceID: item.resolved.Entry.InstanceID, RegistryID: string(item.resolved.Pin.RegistryID),
				Kind: item.kind, Name: item.name, Binding: item.input.Binding,
				GenerationKey: item.generation.Key, Path: item.generation.Path,
			}
			nextProjection := ownership.RegisterProjection{Installations: replaceRegisterInstallation(current, id, next)}
			ownershipFile, err := owner.PrepareRegister(snapshot, nextProjection)
			if err != nil {
				return err
			}
			transition, previousPath, previousKey := "install", "", ""
			if previous != nil {
				previousPath, previousKey = previous.Path, previous.GenerationKey
				transition = "upgrade"
				if previous.GenerationKey == item.generation.Key && previous.Path == item.generation.Path {
					transition = "verify"
				}
			}
			intent, err := registerIntent(binding, kindProfileFor(profile, item.kind), profileBytes,
				item.resolved.Entry.InstanceID, string(item.resolved.Pin.RegistryID), item.kind, item.name,
				item.input.Binding, item.registrationID, transition, previousPath, item.generation.Path,
				previousKey, item.generation.Key, ownershipFile, reads)
			if err != nil {
				return err
			}
			if err := dependencytxn.CommitRegister(ctx, stateDir, intent); err != nil {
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
			current = projection.Installations
		}
		if !pruneDeselected {
			return nil
		}
		selected := make(map[string]bool, len(desired))
		for id := range desired {
			selected[id] = true
		}
		for _, previous := range append([]ownership.RegisterInstallation(nil), current...) {
			if selected[previous.RegistrationID] || previous.Binding.ProfileIdentity != binding.Profile {
				continue
			}
			kindName := previous.Kind[len(binding.Profile.TargetID)+1:]
			kind, ok := profile.Kinds[kindName]
			if !ok || kind.Deliver != "register" {
				continue
			}
			next := ownership.RegisterProjection{Installations: removeRegisterInstallation(current, previous.RegistrationID)}
			ownershipFile, err := owner.PrepareRegister(snapshot, next)
			if err != nil {
				return err
			}
			intent, err := registerIntent(binding, kind, profileBytes, previous.MarketplaceID, previous.RegistryID,
				previous.Kind, previous.Name, previous.Binding, previous.RegistrationID, "unregister",
				previous.Path, "", previous.GenerationKey, "", ownershipFile, reads)
			if err != nil {
				return err
			}
			if err := dependencytxn.CommitRegister(ctx, stateDir, intent); err != nil {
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
			current = projection.Installations
		}
		return nil
	})
}

func checkRegisterPackages(
	binding targetprofile.ApprovalBinding,
	profileBytes []byte,
	packages []marketplace.ResolvedPlacePackage,
) (bool, error) {
	profile, err := targetprofile.Parse(profileBytes, binding.Profile)
	if err != nil {
		return false, err
	}
	var selected []ownership.RegisterInstallation
	for _, resolved := range packages {
		_, localKind, scoped := nameutil.SplitPlaceKind(resolved.Pin.Kind)
		if !scoped || profile.Kinds[localKind].Deliver != "register" {
			continue
		}
		kind := profile.Kinds[localKind]
		registrationID, err := targetprofile.ParseRegisterIdentity(*kind.Identity, resolved.Files)
		if err != nil {
			return false, err
		}
		upsert, err := planPlaceUpsert(binding, profile, binding.CanonicalStateRoot, resolved)
		if err != nil {
			return false, err
		}
		generation, err := packagegen.PlanRegister(packagegen.RegisterInput{
			Binding: upsert.owner.Binding, RegistrationID: registrationID, Files: resolved.Files,
		})
		if err != nil {
			return false, err
		}
		selected = append(selected, ownership.RegisterInstallation{
			InstallationID: RegisterInstallationID(binding), RegistrationID: registrationID,
			MarketplaceID: resolved.Entry.InstanceID, RegistryID: string(resolved.Pin.RegistryID),
			Kind: resolved.Pin.Kind, Name: resolved.Pin.Name, Binding: upsert.owner.Binding,
			GenerationKey: generation.Key, Path: generation.Path,
		})
	}
	sort.Slice(selected, func(i, j int) bool {
		return selected[i].RegistrationID < selected[j].RegistrationID
	})
	owner, err := ownership.Open(binding.CanonicalRoot, ownership.WithStateRoot(binding.CanonicalStateRoot))
	if err != nil {
		return false, err
	}
	snapshot, err := owner.SnapshotState()
	if err != nil {
		return false, err
	}
	projection, err := owner.RegisterFromSnapshot(snapshot)
	if err != nil {
		return false, err
	}
	actual := make([]ownership.RegisterInstallation, 0)
	for _, item := range projection.Installations {
		if item.InstallationID == RegisterInstallationID(binding) && item.Binding.ProfileIdentity == binding.Profile {
			actual = append(actual, item)
		}
	}
	return !slices.Equal(actual, selected), nil
}

func kindProfileFor(profile targetprofile.Profile, kind string) targetprofile.Kind {
	_, local, _ := nameutil.SplitPlaceKind(kind)
	return profile.Kinds[local]
}

func registerIntent(
	binding targetprofile.ApprovalBinding,
	kind targetprofile.Kind,
	profileBytes []byte,
	marketplaceID, registryID, packageKind, packageName string,
	packageBinding targetprofile.Binding,
	registrationID, transition, previousPath, desiredPath, previousKey, desiredKey string,
	ownershipFile dependencytxn.DesiredFile,
	reads []dependencytxn.ReadAssertion,
) (dependencytxn.RegisterIntent, error) {
	workingDirectory, err := os.Getwd()
	if err != nil {
		return dependencytxn.RegisterIntent{}, err
	}
	workingDirectory, err = filepath.EvalSymlinks(workingDirectory)
	if err != nil {
		return dependencytxn.RegisterIntent{}, fmt.Errorf("target.register.execution-context-invalid: cannot pin current directory: %w", err)
	}
	if !filepath.IsAbs(workingDirectory) || filepath.Clean(workingDirectory) != workingDirectory {
		return dependencytxn.RegisterIntent{}, fmt.Errorf("target.register.execution-context-invalid: current directory is not canonical")
	}
	intent := dependencytxn.RegisterIntent{
		TargetRoot: binding.CanonicalRoot, InstallationID: RegisterInstallationID(binding),
		RegistrationID: registrationID, Transition: transition, Approval: binding,
		PreviousPath: previousPath, DesiredPath: desiredPath,
		PreviousGenerationKey: previousKey, DesiredGenerationKey: desiredKey,
		ProfileBytes: append([]byte(nil), profileBytes...), KindName: strings.TrimPrefix(packageKind, binding.Profile.TargetID+"/"),
		WorkingDirectory: workingDirectory, PackageMarketplaceID: marketplaceID, PackageRegistryID: registryID,
		PackageKind: packageKind, PackageName: packageName, PackageBinding: packageBinding,
		Ownership: ownershipFile, ReadAssertions: append([]dependencytxn.ReadAssertion(nil), reads...),
	}
	return intent, nil
}

func replaceRegisterInstallation(current []ownership.RegisterInstallation, id string, next ownership.RegisterInstallation) []ownership.RegisterInstallation {
	out := make([]ownership.RegisterInstallation, 0, len(current)+1)
	replaced := false
	for _, item := range current {
		if item.RegistrationID == id {
			if !replaced {
				out = append(out, next)
				replaced = true
			}
			continue
		}
		out = append(out, item)
	}
	if !replaced {
		out = append(out, next)
	}
	return out
}

func removeRegisterInstallation(current []ownership.RegisterInstallation, id string) []ownership.RegisterInstallation {
	out := make([]ownership.RegisterInstallation, 0, len(current))
	for _, item := range current {
		if item.RegistrationID != id {
			out = append(out, item)
		}
	}
	return out
}
