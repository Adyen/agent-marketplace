package pipeline

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"sort"

	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/packagegen"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

// PlaceRetirementPreview is the safe, read-only summary shown before retirement.
type PlaceRetirementPreview struct {
	InstallationID string   `json:"installation_id"`
	TargetID       string   `json:"adapter_id"`
	CanonicalRoot  string   `json:"canonical_root"`
	StateRoot      string   `json:"state_root"`
	Remove         []string `json:"remove"`
	Ceded          []string `json:"ceded"`
	RemoveEntries  []string `json:"-"`
}

// PlaceRetirementResult reports files actually removed and ceded by retirement.
type PlaceRetirementResult struct {
	Removed        []string
	RemovedEntries []string
	Ceded          []string
}

// PreparedPlaceRetirement pins the retirement context until confirmation.
type PreparedPlaceRetirement struct {
	preview          PlaceRetirementPreview
	stateDir         string
	stateIdentity    fsboundary.Identity
	plan             dependencytxn.PlacePlan
	generations      []placeAggregateGeneration
	aggregateRemoved map[string][]string
}

// Preview returns a copy of the retirement summary.
func (prepared PreparedPlaceRetirement) Preview() PlaceRetirementPreview {
	preview := prepared.preview
	preview.Remove = append([]string(nil), preview.Remove...)
	preview.Ceded = append([]string(nil), preview.Ceded...)
	preview.RemoveEntries = append([]string(nil), preview.RemoveEntries...)
	return preview
}

func validPlaceInstallationID(value string) bool {
	return len(value) == 64 && nameutil.IsCanonicalSHA256Digest("sha256:"+value)
}

func matchPlaceRetirementSelector(selector, stateRoot string) (func(root, target string) bool, error) {
	if validPlaceInstallationID(selector) {
		return func(root, target string) bool {
			return placeInstallationID(target, root, stateRoot) == selector
		}, nil
	}
	if nameutil.IsTargetIdentifier(selector) {
		return func(_, target string) bool {
			return target == selector
		}, nil
	}
	return nil, fmt.Errorf("invalid installation ID or adapter ID")
}

// PreparePlaceRetirement plans retirement from the current XDG ownership store.
func PreparePlaceRetirement(ctx context.Context, installationID string) (PreparedPlaceRetirement, error) {
	matcher, matchErr := matchPlaceRetirementSelector(installationID, "")
	if matchErr != nil {
		return PreparedPlaceRetirement{}, fmt.Errorf("target.place.installation-unavailable: %w", matchErr)
	}
	_ = matcher
	stateDir, err := dependencytxn.StateDir()
	if err != nil {
		return PreparedPlaceRetirement{}, err
	}
	stateRoot := filepath.Dir(stateDir)
	if err := dependencytxn.CheckPending(stateDir); err != nil {
		return PreparedPlaceRetirement{}, err
	}
	stateRootPin, err := openCanonicalPlaceSyncRoot(stateRoot)
	if err != nil {
		return PreparedPlaceRetirement{}, fmt.Errorf("target.place.installation-unavailable: open state root: %w", err)
	}
	defer func() { _ = stateRootPin.Close() }()
	stateIdentity := stateRootPin.Identity()
	matcher, _ = matchPlaceRetirementSelector(installationID, stateRoot)
	rootPath, targetID, err := ownership.FindPlaceInstallation(ctx, stateRoot, matcher)
	if err != nil {
		return PreparedPlaceRetirement{}, err
	}
	resolvedID := placeInstallationID(targetID, rootPath, stateRoot)
	root, err := openCanonicalPlaceSyncRoot(rootPath)
	if err != nil {
		return PreparedPlaceRetirement{}, fmt.Errorf("target.place.installation-unavailable: open recorded root: %w", err)
	}
	defer func() { _ = root.Close() }()
	owner, err := ownership.Open(root.Path(), ownership.WithStateRoot(stateRoot))
	if err != nil {
		return PreparedPlaceRetirement{}, err
	}
	snapshot, err := owner.SnapshotState()
	if err != nil {
		return PreparedPlaceRetirement{}, err
	}
	projection, err := owner.PlaceFromSnapshot(snapshot)
	if err != nil {
		return PreparedPlaceRetirement{}, err
	}
	if placeInstallationID(targetID, root.Path(), stateRoot) != resolvedID {
		return PreparedPlaceRetirement{}, fmt.Errorf("target.place.installation-unavailable: installation changed during lookup")
	}
	planned, err := planPlaceRetirement(ctx, root, projection, targetID)
	if err != nil {
		return PreparedPlaceRetirement{}, err
	}
	if len(planned.Unproven) != 0 {
		return PreparedPlaceRetirement{}, fmt.Errorf("target.place.retirement-unproven: cannot retire files without parent proof: %v", planned.Unproven)
	}
	desired, err := owner.PreparePlace(snapshot, planned.Projection)
	if err != nil {
		return PreparedPlaceRetirement{}, err
	}
	remove := make([]string, 0, len(planned.Prunes))
	for _, prune := range planned.Prunes {
		remove = append(remove, prune.Path)
	}
	sort.Strings(remove)
	removeEntries := make([]string, 0)
	for _, entries := range planned.AggregateRemoved {
		removeEntries = append(removeEntries, entries...)
	}
	sort.Strings(removeEntries)
	ceded := append(append([]string(nil), planned.Ceded...), planned.AggregateCeded...)
	sort.Strings(ceded)
	preview := PlaceRetirementPreview{
		InstallationID: resolvedID, TargetID: targetID,
		CanonicalRoot: root.Path(), StateRoot: stateRoot,
		Remove: remove, Ceded: ceded, RemoveEntries: removeEntries,
	}
	plan := dependencytxn.PlacePlan{
		Root: root.Path(), RootIdentity: root.Identity(),
		Ownership: desired, Writes: append([]dependencytxn.PlaceWrite(nil), planned.Writes...),
		Prunes: append([]dependencytxn.PlacePrune(nil), planned.Prunes...),
	}
	stateRootNow, err := openCanonicalPlaceSyncRoot(stateRoot)
	if err != nil {
		return PreparedPlaceRetirement{}, fmt.Errorf("target.place.installation-unavailable: reopen state root: %w", err)
	}
	stateRootSame := stateIdentity.SameObject(stateRootNow.Identity())
	closeErr := stateRootNow.Close()
	if closeErr != nil {
		return PreparedPlaceRetirement{}, closeErr
	}
	if !stateRootSame {
		return PreparedPlaceRetirement{}, fmt.Errorf("target.place.retirement-context-changed: state root changed during preparation")
	}
	return PreparedPlaceRetirement{
		preview: preview, stateDir: stateDir, stateIdentity: stateIdentity, plan: plan,
		generations:      append([]placeAggregateGeneration(nil), planned.Generations...),
		aggregateRemoved: planned.AggregateRemoved,
	}, nil
}

// CommitPreparedPlaceRetirement revalidates the confirmed context before pruning.
func CommitPreparedPlaceRetirement(ctx context.Context, prepared PreparedPlaceRetirement) (PlaceRetirementResult, error) {
	current, err := PreparePlaceRetirement(ctx, prepared.preview.InstallationID)
	if err != nil {
		return PlaceRetirementResult{}, err
	}
	if current.stateDir != prepared.stateDir ||
		!current.stateIdentity.SameObject(prepared.stateIdentity) ||
		current.plan.Root != prepared.plan.Root ||
		!current.plan.RootIdentity.SameObject(prepared.plan.RootIdentity) ||
		!reflect.DeepEqual(current.preview, prepared.preview) ||
		current.plan.Ownership.Path != prepared.plan.Ownership.Path ||
		current.plan.Ownership.Expected != prepared.plan.Ownership.Expected ||
		current.plan.Ownership.ExpectedMode != prepared.plan.Ownership.ExpectedMode ||
		current.plan.Ownership.Mode != prepared.plan.Ownership.Mode ||
		!reflect.DeepEqual(current.plan.Prunes, prepared.plan.Prunes) ||
		!reflect.DeepEqual(current.plan.Writes, prepared.plan.Writes) ||
		!reflect.DeepEqual(current.generations, prepared.generations) ||
		!reflect.DeepEqual(current.aggregateRemoved, prepared.aggregateRemoved) {
		return PlaceRetirementResult{}, fmt.Errorf("target.place.retirement-context-changed: recorded installation changed during confirmation")
	}
	if err := ctx.Err(); err != nil {
		return PlaceRetirementResult{}, err
	}
	var committed dependencytxn.PlaceResult
	commit := func() error {
		if len(current.generations) > 0 {
			if err := dependencytxn.CheckPending(current.stateDir); err != nil {
				return err
			}
			if err := publishPlaceAggregateGenerationsUnderPackagesLock(current.generations); err != nil {
				return err
			}
		}
		var err error
		committed, err = dependencytxn.CommitPlace(ctx, current.stateDir, current.plan, ownership.PlaceSafetyBackupOption())
		return err
	}
	if len(current.generations) > 0 {
		err = packagegen.WithPackagesLock(ctx, commit)
	} else {
		err = commit()
	}
	if err != nil {
		return PlaceRetirementResult{}, err
	}
	pruneSet := make(map[string]struct{}, len(current.plan.Prunes))
	for _, prune := range current.plan.Prunes {
		pruneSet[prune.Path] = struct{}{}
	}
	removedSet := make(map[string]struct{})
	for _, path := range committed.Changed {
		if _, ok := pruneSet[path]; ok {
			removedSet[path] = struct{}{}
		}
	}
	result := PlaceRetirementResult{
		Ceded: placeCededPaths(current.preview.Ceded, current.plan.Prunes, committed.Retained),
	}
	changed := make(map[string]struct{}, len(committed.Changed))
	for _, path := range committed.Changed {
		changed[path] = struct{}{}
	}
	for file, entries := range current.aggregateRemoved {
		if _, exists := changed[file]; exists {
			result.RemovedEntries = append(result.RemovedEntries, entries...)
		}
	}
	sort.Strings(result.RemovedEntries)
	result.RemovedEntries = slices.Compact(result.RemovedEntries)
	for path := range removedSet {
		result.Removed = append(result.Removed, path)
	}
	sort.Strings(result.Removed)
	return result, nil
}

// Retained file prunes release ownership, but retained directories stay recorded.
func placeCededPaths(planned []string, prunes []dependencytxn.PlacePrune, retained []string) []string {
	ceded := make(map[string]struct{}, len(planned)+len(retained))
	for _, path := range planned {
		ceded[path] = struct{}{}
	}
	retainedSet := make(map[string]bool, len(retained))
	for _, path := range retained {
		retainedSet[path] = true
	}
	for _, prune := range prunes {
		if prune.Directory == nil && retainedSet[prune.Path] {
			ceded[prune.Path] = struct{}{}
		}
	}
	var paths []string
	for path := range ceded {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}
