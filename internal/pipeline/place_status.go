package pipeline

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"

	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/place"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

type PlaceTargetView struct {
	TargetID, ApprovalStatus, CanonicalRoot, InstallationID, ProfileRevision string
	Enabled                                                                  bool
}

type PlaceCollision struct {
	TargetID, PackageID, Kind, Name, DestinationPath, Guidance string
}

type DeployedPlaceView struct {
	Targets    []PlaceTargetView
	Packages   []PlaceStatusRow
	Collisions []PlaceCollision
}

type PlaceStatusRow struct {
	TargetID          string
	InstallationID    string
	CanonicalRoot     string
	ApprovalStatus    string
	Kind              string
	Name              string
	Placement         string
	ProfileRevision   string
	PackageRevision   string
	CheckName         string
	CheckScope        string
	Verification      string
	Verified          bool
	HostVersion       string
	HostVersionStatus string
	ManualSetup       []string
	UnmetRequires     []string
	RuntimeEvidence   string
	Drift             []string
}

// InspectDeployedPlaceView reads selected profile, ownership, and destination
// evidence using cached Marketplace data only. It never runs host commands or
// changes files.
func InspectDeployedPlaceView(ctx context.Context, resolved ResolveResult) (DeployedPlaceView, []error) {
	var view DeployedPlaceView
	var warnings []error
	view.Packages, warnings = InspectDeployedPlaceStatus(ctx, resolved)
	targets := append([]string(nil), resolved.placeTargets...)
	if len(targets) == 0 || len(resolved.ConfigErrors) > 0 || resolved.placeConfig == nil {
		return view, warnings
	}
	sort.Strings(targets)
	environment, err := currentPlaceApprovalEnvironment()
	if err != nil {
		return view, append(warnings, err)
	}
	stateDir, err := dependencytxn.StateDir()
	if err != nil {
		return view, append(warnings, err)
	}
	if filepath.Dir(stateDir) != environment.CanonicalStateRoot {
		return view, append(warnings, errors.New("ownership state root differs from current environment"))
	}
	approvedProfiles := make(map[targetprofile.Identity][]byte, len(targets))
	approvedRoots := make(map[string]string, len(targets))
	profileByTarget := make(map[string]targetprofile.Identity, len(targets))
	for _, targetID := range targets {
		if err := ctx.Err(); err != nil {
			return view, append(warnings, err)
		}
		identity, raw, err := readSelectedPlaceProfile(
			ctx, resolved.placeConfig, resolved.placeProfileSelector, resolved.placeProfileReader,
			targetID, resolver.MarketplaceResolveModeCachedNoFetch,
		)
		if err != nil {
			view.Targets = append(view.Targets, PlaceTargetView{
				TargetID: targetID, Enabled: true, ApprovalStatus: "profile unavailable",
			})
			warnings = append(warnings, fmt.Errorf("target.place.profile-unavailable: target %s: %w", targetID, err))
			continue
		}
		profile, parseErr := targetprofile.Parse(raw, identity)
		if parseErr != nil {
			view.Targets = append(view.Targets, PlaceTargetView{
				TargetID: targetID, Enabled: true, ApprovalStatus: "profile unavailable",
			})
			warnings = append(warnings, fmt.Errorf("target.place.profile-unavailable: target %s: %w", targetID, parseErr))
			continue
		}
		root, _, rootErr := targetprofile.ResolvePlaceRoot(
			profile, identity, environment.ForProfile(profile),
		)
		if rootErr != nil {
			view.Targets = append(view.Targets, PlaceTargetView{
				TargetID: targetID, Enabled: true, ApprovalStatus: "root unavailable",
				ProfileRevision: identity.RevisionDigest,
			})
			warnings = append(warnings, fmt.Errorf("target.place.root-unavailable: target %s: %w", targetID, rootErr))
			continue
		}
		approval := "pending-approval"
		binding, bindErr := resolvePlaceApprovalBinding(profile, identity, environment)
		if bindErr == nil && targetprofile.RequireApproval(binding) == nil {
			approval = "approved"
			approvedRoots[targetID] = root
			profileByTarget[targetID] = identity
			approvedProfiles[identity] = append([]byte(nil), raw...)
		}
		view.Targets = append(view.Targets, PlaceTargetView{
			TargetID: targetID, Enabled: true, ApprovalStatus: approval, CanonicalRoot: root,
			InstallationID:  placeInstallationID(targetID, root, environment.CanonicalStateRoot),
			ProfileRevision: identity.RevisionDigest,
		})
	}
	if len(approvedRoots) == 0 || len(approvedProfiles) == 0 {
		return view, warnings
	}
	configured, err := marketplace.NewResolver().ResolvePlacePackages(
		ctx, resolved.placeConfig, approvedProfiles, resolver.MarketplaceResolveModeCachedNoFetch,
	)
	if err != nil {
		return view, append(warnings, fmt.Errorf("target.place.package-inspection-unavailable: %w", err))
	}
	for _, targetID := range targets {
		root := approvedRoots[targetID]
		if root == "" {
			continue
		}
		identity := profileByTarget[targetID]
		direct, err := resolveDirectPlacePackages(ctx, resolved.placeConfig, resolved.placeEvidence,
			map[targetprofile.Identity][]byte{identity: approvedProfiles[identity]})
		if err != nil {
			warnings = append(warnings, fmt.Errorf("target.place.package-inspection-unavailable: target %s: %w", targetID, err))
			continue
		}
		candidates := direct
		for _, pkg := range configured {
			pkgTarget, _, scoped := nameutil.SplitPlaceKind(resolvedPlaceKind(pkg))
			if scoped && pkgTarget == targetID {
				candidates = append(candidates, pkg)
			}
		}
		if len(candidates) == 0 {
			continue
		}
		collisions, inspectErr := inspectPlaceDestinationCollisions(ctx, root, environment.CanonicalStateRoot, targetID, candidates)
		if inspectErr != nil {
			if errors.Is(inspectErr, fs.ErrNotExist) {
				continue
			}
			warnings = append(warnings, fmt.Errorf("target.place.collision-inspection-unavailable: target %s: %w", targetID, inspectErr))
			continue
		}
		view.Collisions = append(view.Collisions, collisions...)
	}
	return view, warnings
}

func inspectPlaceDestinationCollisions(
	ctx context.Context,
	rootPath, stateRoot, targetID string,
	configured []marketplace.ResolvedPlacePackage,
) ([]PlaceCollision, error) {
	root, err := openCanonicalPlaceSyncRoot(rootPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	owner, err := ownership.Open(root.Path(), ownership.WithStateRoot(stateRoot))
	if err != nil {
		return nil, err
	}
	snapshot, err := owner.SnapshotState()
	if err != nil {
		return nil, err
	}
	projection, err := owner.PlaceFromSnapshot(snapshot)
	if err != nil {
		return nil, err
	}
	installed := placeProjectionPackages(projection)
	desired := make([]place.Package, 0, len(configured))
	byID := make(map[string]marketplace.ResolvedPlacePackage, len(configured))
	paths := make(map[string]struct{})
	for _, pkg := range configured {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		id := resolvedPlacePackageID(pkg)
		files := make([]place.File, 0, len(pkg.Files))
		for _, file := range pkg.Files {
			if file.Aggregate != "" {
				// Aggregate fragments claim entries, not the whole file.
				continue
			}
			files = append(files, place.File{
				Path: file.DestinationPath, Digest: ownership.Digest(file.Bytes), Mode: file.Mode,
			})
			paths[file.DestinationPath] = struct{}{}
		}
		if len(files) == 0 {
			continue
		}
		desired = append(desired, place.Package{
			ID: id, Revision: resolvedPlaceRevision(pkg), Files: files,
		})
		byID[id] = pkg
	}
	for _, pkg := range installed {
		for _, file := range pkg.Files {
			paths[file.Path] = struct{}{}
		}
	}
	observed, err := observePlacePaths(root, paths)
	if err != nil {
		return nil, err
	}
	plan, err := place.BuildPlan(installed, desired, observed)
	if err != nil {
		return nil, err
	}
	var collisions []PlaceCollision
	for _, refusal := range plan.Refused {
		if refusal.Reason != "unowned path is occupied" {
			continue
		}
		pkg, ok := byID[refusal.PackageID]
		if !ok {
			continue
		}
		collisions = append(collisions, PlaceCollision{
			TargetID: targetID, PackageID: refusal.PackageID, Kind: resolvedPlaceKind(pkg),
			Name: resolvedPlaceName(pkg), DestinationPath: refusal.Path,
			Guidance: "Move or remove the unmanaged file yourself, then retry. Agent Marketplace will not adopt or overwrite it.",
		})
	}
	return collisions, nil
}

// InspectDeployedPlaceStatus reads installed place ownership and file state
// for the currently enabled, deployed Git-backed profiles. It never runs host
// commands or changes ownership state.
func InspectDeployedPlaceStatus(ctx context.Context, resolved ResolveResult) ([]PlaceStatusRow, []error) {
	targets := append([]string(nil), resolved.placeTargets...)
	if len(targets) == 0 || len(resolved.ConfigErrors) > 0 || resolved.placeConfig == nil {
		return nil, nil
	}
	sort.Strings(targets)
	warn := func(targetID string, err error) error {
		return fmt.Errorf("target.place.ownership-unavailable: target %s: %w", targetID, err)
	}
	allTargetsWarn := func(err error) []error {
		warnings := make([]error, 0, len(targets))
		for _, targetID := range targets {
			warnings = append(warnings, warn(targetID, err))
		}
		return warnings
	}
	if resolved.placeProfileReader == nil {
		return nil, allTargetsWarn(errors.New("deployed profile reader is unavailable"))
	}
	environment, err := currentPlaceApprovalEnvironment()
	if err != nil {
		return nil, allTargetsWarn(err)
	}
	stateDir, err := dependencytxn.StateDir()
	if err != nil {
		return nil, allTargetsWarn(err)
	}
	if filepath.Dir(stateDir) != environment.CanonicalStateRoot {
		return nil, allTargetsWarn(errors.New("ownership state root differs from current environment"))
	}
	if err := dependencytxn.CheckPending(stateDir); err != nil {
		return nil, allTargetsWarn(err)
	}
	var rows []PlaceStatusRow
	var warnings []error
	for _, targetID := range targets {
		if err := ctx.Err(); err != nil {
			warnings = append(warnings, warn(targetID, err))
			break
		}
		identity, raw, err := readSelectedPlaceProfile(
			ctx, resolved.placeConfig, resolved.placeProfileSelector, resolved.placeProfileReader,
			targetID, resolver.MarketplaceResolveModeCachedNoFetch,
		)
		if err != nil {
			warnings = append(warnings, warn(targetID, err))
			continue
		}
		profile, err := targetprofile.Parse(raw, identity)
		if err != nil {
			warnings = append(warnings, warn(targetID, err))
			continue
		}
		root, _, err := targetprofile.ResolvePlaceRoot(
			profile, identity, environment.ForProfile(profile),
		)
		if err != nil {
			warnings = append(warnings, warn(targetID, err))
			continue
		}
		approvalStatus := "pending-approval"
		if binding, bindErr := resolvePlaceApprovalBinding(profile, identity, environment); bindErr == nil {
			if approveErr := targetprofile.RequireApproval(binding); approveErr == nil {
				approvalStatus = "approved"
			}
		}
		targetRows, err := inspectDeployedPlaceStatusTarget(
			ctx, targetID, identity, profile, root, environment.CanonicalStateRoot, approvalStatus,
		)
		if err != nil {
			warnings = append(warnings, warn(targetID, err))
			continue
		}
		rows = append(rows, targetRows...)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].TargetID != rows[j].TargetID {
			return rows[i].TargetID < rows[j].TargetID
		}
		if rows[i].Kind != rows[j].Kind {
			return rows[i].Kind < rows[j].Kind
		}
		return rows[i].Name < rows[j].Name
	})
	return rows, warnings
}

func inspectDeployedPlaceStatusTarget(
	ctx context.Context,
	targetID string,
	identity targetprofile.Identity,
	profile targetprofile.Profile,
	rootPath, stateRoot, approvalStatus string,
) (rows []PlaceStatusRow, retErr error) {
	root, err := openCanonicalPlaceSyncRoot(rootPath)
	if err != nil {
		return nil, err
	}
	rootIdentity := root.Identity()
	defer func() { retErr = errors.Join(retErr, root.Close()) }()
	owner, err := ownership.Open(root.Path(), ownership.WithStateRoot(stateRoot))
	if err != nil {
		return nil, err
	}
	if owner.CanonicalRoot() != rootPath {
		return nil, fmt.Errorf("ownership root differs from current profile root")
	}
	snapshot, err := owner.SnapshotState()
	if err != nil {
		return nil, err
	}
	if !snapshot.HasRecord() {
		return nil, errors.New("no ownership record exists for the current target root")
	}
	projection, err := owner.PlaceFromSnapshot(snapshot)
	if err != nil {
		return nil, err
	}
	installed := make(map[string]struct{}, len(projection.Packages))
	for _, pkg := range projection.Packages {
		installed[pkg.Kind+"/"+pkg.Name] = struct{}{}
	}
	for _, pkg := range projection.Packages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if pkg.Binding.ProfileIdentity.TargetID != targetID {
			continue
		}
		drift, err := placeOwnedFileDrift(ctx, root, pkg.Files)
		if err != nil {
			return nil, err
		}
		row := PlaceStatusRow{
			TargetID: targetID, InstallationID: placeInstallationID(targetID, rootPath, stateRoot),
			CanonicalRoot: rootPath, ApprovalStatus: approvalStatus,
			Kind: pkg.Kind, Name: pkg.Name, Placement: "placed",
			ProfileRevision: pkg.Binding.ProfileIdentity.RevisionDigest,
			PackageRevision: pkg.Binding.PackageContentDigest,
			Verification:    "unknown", ManualSetup: append([]string(nil), pkg.ManualSetup...),
			RuntimeEvidence: "not exercised", Drift: drift,
		}
		for _, required := range pkg.DeclaredRequires {
			if _, ok := installed[required]; !ok {
				row.UnmetRequires = append(row.UnmetRequires, required)
			}
		}
		_, localKind, scoped := nameutil.SplitPlaceKind(pkg.Kind)
		kind, configured := profile.Kinds[localKind]
		if verification := pkg.Verification; verification != nil {
			row.CheckName, row.CheckScope = verification.Check, verification.Scope
			row.Verified = verification.Outcome == "pass"
			switch verification.Outcome {
			case "pass":
				row.Verification = "passed"
			case "fail":
				row.Verification = "failed"
			}
			row.HostVersion = verification.HostVersion
			row.HostVersionStatus = verification.HostVersionStatus
		} else if pkg.Binding.ProfileIdentity == identity {
			if scoped && configured && kind.Verify != "" {
				row.Verification = "verification-pending"
				row.CheckName = kind.Verify
				row.CheckScope = profile.Checks[kind.Verify].Scope
			} else {
				row.Verification = "not-configured"
			}
		}
		rows = append(rows, row)
	}
	currentRoot, err := openCanonicalPlaceSyncRoot(rootPath)
	if err != nil {
		return nil, fmt.Errorf("reopen current target root: %w", err)
	}
	sameRoot := rootIdentity.SameObject(currentRoot.Identity())
	closeErr := currentRoot.Close()
	if closeErr != nil {
		return nil, fmt.Errorf("close revalidated target root: %w", closeErr)
	}
	if !sameRoot {
		return nil, errors.New("current target root changed while reading ownership")
	}
	return rows, nil
}
