package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/packagegen"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

func TestCommitPlacePackagesOrdersIndexedPrerequisites(t *testing.T) {
	profileBytes := []byte(strings.Replace(
		placeAdmissionProfileYAML,
		"kinds: {mod: {deliver: place, into: [mods/]}}",
		"kinds: {mod: {deliver: place, into: [mods/]}, layout: {deliver: place, into: [layouts/]}}",
		1,
	))
	if bytes.Equal(profileBytes, []byte(placeAdmissionProfileYAML)) {
		t.Fatal("could not extend fixture profile with layout delivery")
	}
	fixture := newPlaceAdmissionFixtureWithProfile(t, profileBytes)
	setPlacePublishEnvironment(t, fixture)
	if err := targetprofile.RecordApproval(fixture.binding); err != nil {
		t.Fatal(err)
	}
	layout := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/layout", "layout", []targetprofile.PackageFile{{
		SourcePath: "payload/layout.yaml", DestinationPath: "layouts/layout.yaml",
		Mode: 0o644, Bytes: []byte("layout fixture\n"),
	}})
	mod := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/mod", "mod", []targetprofile.PackageFile{{
		SourcePath: "payload/mod.md", DestinationPath: "mods/mod/guide.md",
		Mode: 0o644, Bytes: []byte("mod fixture\n"),
	}})
	layoutID := placePackageID(layout.Entry.URL, layout.Revision.Coordinate)
	modID := placePackageID(mod.Entry.URL, mod.Revision.Coordinate)
	if layoutID >= modID {
		t.Fatalf("test package IDs are not ordered to expose dependency ordering: layout=%s mod=%s", layoutID, modID)
	}
	layout.Revision.Requires = `[{"kind":"invented-app/mod","name":"mod"}]`

	result, err := CommitPlaceUpserts(
		context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{layout, mod},
	)
	if err != nil {
		t.Fatalf("commit dependent layout and mod: %v", err)
	}
	modWrite := slices.Index(result.Changed, "mods/mod/guide.md")
	layoutWrite := slices.Index(result.Changed, "layouts/layout.yaml")
	if modWrite < 0 || layoutWrite < 0 || modWrite >= layoutWrite {
		t.Fatalf("upsert changes = %v; want mod before layout", result.Changed)
	}

	owner, snapshot := openPlacePublishOwnership(t, fixture)
	projection, err := owner.PlaceFromSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var layoutOwner, modOwner *ownership.PlacePackage
	for i := range projection.Packages {
		switch projection.Packages[i].Kind {
		case "invented-app/layout":
			layoutOwner = &projection.Packages[i]
		case "invented-app/mod":
			modOwner = &projection.Packages[i]
		}
	}
	if layoutOwner == nil || modOwner == nil || modOwner.ID != modID ||
		len(layoutOwner.Requires) != 1 || layoutOwner.Requires[0] != modID {
		t.Fatalf("owner projection lost indexed prerequisite edge: %#v; layout id=%s mod id=%s", projection, layoutID, modID)
	}

	pruned, _, err := commitPlaceChanges(
		context.Background(), fixture.binding, fixture.raw, fixture.env, nil, true, false,
	)
	if err != nil {
		t.Fatalf("prune dependent packages: %v", err)
	}
	layoutPrune := slices.Index(pruned.Changed, "layouts/layout.yaml")
	modPrune := slices.Index(pruned.Changed, "mods/mod/guide.md")
	if layoutPrune < 0 || modPrune < 0 || layoutPrune >= modPrune {
		t.Fatalf("prune changes = %v; want layout before mod", pruned.Changed)
	}
	for _, path := range []string{
		filepath.Join(fixture.root, "layouts", "layout.yaml"),
		filepath.Join(fixture.root, "mods", "mod", "guide.md"),
	} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("pruned package path %s remains: %v", path, err)
		}
	}
	owner, snapshot = openPlacePublishOwnership(t, fixture)
	projection, err = owner.PlaceFromSnapshot(snapshot)
	if err != nil || len(projection.Packages) != 0 {
		t.Fatalf("ownership after dependent prune = %#v, %v; want empty", projection, err)
	}
}

// spec: target-profile-aggregates/fragment-only-package-imports-and-materializes-without-placed-files
// spec: owned-entry-reconciliation/cede-policy-records-a-non-secret-tombstone-without-overwriting-user-edits
// spec: target-profile-aggregates/re-adding-a-ceded-entry-requires-package-removal-and-reinstall
// spec: target-profile-aggregates/deselection-prunes-unchanged-owned-entries-and-preserves-edited-and-unowned-values
func TestCommitPlaceFragmentOnlyAggregateCedesAndRetires(t *testing.T) {
	profileBytes := placePublishAggregateProfile()
	fixture := newPlaceAdmissionFixtureWithProfile(t, profileBytes)
	setPlacePublishEnvironment(t, fixture)
	if err := targetprofile.RecordApproval(fixture.binding); err != nil {
		t.Fatal(err)
	}
	aggregatePath := filepath.Join(fixture.root, "keys.json")
	initial := []byte("{\n  \"terminal\": {\"user\": {\"key\": \"alt+u\"}}\n}\n")
	if err := os.WriteFile(aggregatePath, initial, 0o640); err != nil {
		t.Fatal(err)
	}
	pkg := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/shortcuts", "sample", []targetprofile.PackageFile{{
		SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys",
		Mode: 0o644, Bytes: []byte(`{"global":{"binding":{"key":"alt+x"}}}`),
	}})
	result, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{pkg})
	if err != nil {
		t.Fatalf("publish fragment-only package: %v", err)
	}
	if !slices.Contains(result.Changed, "keys.json") {
		t.Fatalf("aggregate publication changes = %v", result.Changed)
	}
	merged, err := os.ReadFile(aggregatePath)
	if err != nil || !bytes.Contains(merged, []byte(`"terminal": {"user": {"key": "alt+u"}}`)) ||
		!bytes.Contains(merged, []byte(`"binding": {"key":"alt+x"}`)) {
		t.Fatalf("merged aggregate = %s, %v", merged, err)
	}
	owner, snapshot := openPlacePublishOwnership(t, fixture)
	projection, err := owner.PlaceFromSnapshot(snapshot)
	if err != nil || len(projection.Packages) != 1 || len(projection.Packages[0].Files) != 0 ||
		len(projection.ProfileEntries) != 1 {
		t.Fatalf("fragment-only ownership = %#v, %v", projection, err)
	}
	backups, err := owner.SafetyBackups("keys.json")
	if err != nil || len(backups) != 1 {
		t.Fatalf("aggregate safety backups = %#v, %v", backups, err)
	}
	if err := os.WriteFile(aggregatePath, []byte(`{"terminal":{"user":{"key":"alt+u"}},"global":{"binding":{"key":"user"}}}`), 0o640); err != nil {
		t.Fatal(err)
	}
	cededResult, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{pkg})
	if err != nil {
		t.Fatalf("cede edited aggregate: %v", err)
	}
	cededWarning := strings.Join(cededResult.Warnings, "\n")
	if !strings.Contains(cededWarning, "target.place.ceded: keys.json/global/binding") ||
		strings.Contains(cededWarning, "user") {
		t.Fatalf("aggregate cede warning = %q, want entry path without its value", cededWarning)
	}
	repeatedCede, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{pkg})
	if err != nil || strings.Contains(strings.Join(repeatedCede.Warnings, "\n"), "target.place.ceded") {
		t.Fatalf("repeat cede warning = %v, err=%v; want no transition diagnostic", repeatedCede.Warnings, err)
	}
	edited, err := os.ReadFile(aggregatePath)
	if err != nil || !bytes.Contains(edited, []byte(`"key":"user"`)) {
		t.Fatalf("edited aggregate was overwritten: %s, %v", edited, err)
	}
	owner, snapshot = openPlacePublishOwnership(t, fixture)
	projection, err = owner.PlaceFromSnapshot(snapshot)
	if err != nil || len(projection.ProfileEntries) != 0 || len(projection.CededProfileEntries) != 1 {
		t.Fatalf("ceded ownership = %#v, %v", projection, err)
	}
	_, _, err = commitPlaceChanges(context.Background(), fixture.binding, fixture.raw, fixture.env, nil, true, false)
	if err != nil {
		t.Fatalf("retire aggregate-only package: %v", err)
	}
	owner, snapshot = openPlacePublishOwnership(t, fixture)
	projection, err = owner.PlaceFromSnapshot(snapshot)
	if err != nil || len(projection.Packages) != 0 || len(projection.CededProfileEntries) != 0 {
		t.Fatalf("ownership after package removal = %#v, %v", projection, err)
	}
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{pkg}); err != nil {
		t.Fatalf("reinstall collision preview: %v", err)
	}
	reinstalled, err := os.ReadFile(aggregatePath)
	if err != nil || !bytes.Contains(reinstalled, []byte(`"key":"user"`)) {
		t.Fatalf("reinstall overwrote unmanaged value: %s, %v", reinstalled, err)
	}
	owner, snapshot = openPlacePublishOwnership(t, fixture)
	projection, err = owner.PlaceFromSnapshot(snapshot)
	if err != nil || len(projection.Packages) != 0 {
		t.Fatalf("reinstall collision claimed package: %#v, %v", projection, err)
	}
	cleanPackage := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/shortcuts", "sample", []targetprofile.PackageFile{{
		SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys",
		Mode: 0o644, Bytes: []byte(`{"global":{"cleanup":{"key":"alt+c"}}}`),
	}})
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{cleanPackage}); err != nil {
		t.Fatalf("publish clean aggregate entry: %v", err)
	}
	retirement, err := PreparePlaceRetirement(context.Background(), PlaceInstallationID(fixture.binding))
	if err != nil {
		t.Fatalf("prepare aggregate retirement: %v", err)
	}
	preview := retirement.Preview()
	if !slices.Equal(preview.Remove, []string{}) ||
		!slices.Equal(preview.RemoveEntries, []string{"keys.json/global/cleanup"}) ||
		slices.Contains(preview.Ceded, "keys.json") {
		t.Fatalf("aggregate retirement preview = %#v; want entry-level removal and no file cession", preview)
	}
	preview.RemoveEntries[0] = "changed by caller"
	if got := retirement.Preview().RemoveEntries; !slices.Equal(got, []string{"keys.json/global/cleanup"}) {
		t.Fatalf("retirement preview exposed internal entry slice: %v", got)
	}
	retiredResult, err := CommitPreparedPlaceRetirement(context.Background(), retirement)
	if err != nil {
		t.Fatalf("commit aggregate retirement: %v", err)
	}
	if !slices.Equal(retiredResult.Removed, []string{}) ||
		!slices.Equal(retiredResult.RemovedEntries, []string{"keys.json/global/cleanup"}) ||
		slices.Contains(retiredResult.Ceded, "keys.json") {
		t.Fatalf("aggregate retirement result = %#v; want entry-level removal and no file cession", retiredResult)
	}
	retired, err := os.ReadFile(aggregatePath)
	if err != nil || bytes.Contains(retired, []byte("cleanup")) || !bytes.Contains(retired, []byte(`"key":"user"`)) {
		t.Fatalf("selective aggregate retirement = %s, %v", retired, err)
	}
	deselected := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/shortcuts", "deselected",
		[]targetprofile.PackageFile{placePublishAggregateFile("keys",
			[]byte(`{"global":{"edited":{"key":"alt+e"},"sibling":{"key":"alt+s"}}}`))})
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{deselected}); err != nil {
		t.Fatalf("publish aggregate entries for deselection: %v", err)
	}
	userValue := []byte(`{ "key" : "user", "metadata" : [ 1, 2 ] }`)
	terminalUser := []byte(`{ "key" : "alt+u", "metadata" : "terminal" }`)
	globalBinding := []byte(`{ "key" : "alt+b", "metadata" : "global" }`)
	diskEdit := append([]byte(`{"terminal":{"user":`), terminalUser...)
	diskEdit = append(diskEdit, []byte(`},"global":{"binding":`)...)
	diskEdit = append(diskEdit, globalBinding...)
	diskEdit = append(diskEdit, []byte(`,"edited":`)...)
	diskEdit = append(diskEdit, userValue...)
	diskEdit = append(diskEdit, []byte(`,"sibling":{"key":"alt+s"}}}`)...)
	if err := os.WriteFile(aggregatePath, diskEdit, 0o640); err != nil {
		t.Fatal(err)
	}
	committed, ceded, err := commitPlaceChanges(context.Background(), fixture.binding, fixture.raw, fixture.env, nil, true, false)
	if err != nil || len(ceded) != 0 {
		t.Fatalf("deselection package cessions=%v, err=%v; aggregate cessions belong in warnings", ceded, err)
	}
	deselectedBytes, err := os.ReadFile(aggregatePath)
	if err != nil || !bytes.Contains(deselectedBytes, terminalUser) || !bytes.Contains(deselectedBytes, globalBinding) ||
		!bytes.Contains(deselectedBytes, userValue) || bytes.Contains(deselectedBytes, []byte("sibling")) {
		t.Fatalf("deselected aggregate = %s, %v; want exact edited value without sibling", deselectedBytes, err)
	}
	if !slices.Contains(committed.Warnings, "target.place.ceded: keys.json/global/edited") {
		t.Fatalf("deselection warnings = %v; want the edited aggregate entry reported as ceded", committed.Warnings)
	}
	owner, snapshot = openPlacePublishOwnership(t, fixture)
	projection, err = owner.PlaceFromSnapshot(snapshot)
	if err != nil || len(projection.Packages) != 0 || len(projection.ProfileEntries) != 0 ||
		len(projection.CededProfileEntries) != 0 {
		t.Fatalf("ownership after deselection = %#v, %v", projection, err)
	}
}

// spec: materialization/colliding-aggregate-fragment-refuses-the-package-as-a-unit-before-file-writes
func TestCommitPlaceAggregateConflictKeepsInstalledProjectionAndInstallsSibling(t *testing.T) {
	fixture := newApprovedPlaceAggregateFixture(t)
	oldPackage := resolvedPlacePackageForPublishWithFiles(t, fixture, []targetprofile.PackageFile{
		{SourcePath: "payload/guide.md", DestinationPath: "mods/sample/guide.md", Mode: 0o644, Bytes: []byte("installed\n")},
		{SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys", Mode: 0o644,
			Bytes: []byte(`{"global":{"old":{"key":"alt+o"}}}`)},
	})
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{oldPackage}); err != nil {
		t.Fatalf("install mixed package: %v", err)
	}
	aggregatePath := filepath.Join(fixture.root, "keys.json")
	userBytes := []byte(`{"global":{"old":{"key":"alt+o"},"new":{"key":"user"}}}`)
	if err := os.WriteFile(aggregatePath, userBytes, 0o640); err != nil {
		t.Fatal(err)
	}
	updated := resolvedPlacePackageForPublishWithFiles(t, fixture, []targetprofile.PackageFile{
		{SourcePath: "payload/guide.md", DestinationPath: "mods/sample/guide.md", Mode: 0o644, Bytes: []byte("updated\n")},
		{SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys", Mode: 0o644,
			Bytes: []byte(`{"global":{"new":{"key":"alt+n"}}}`)},
	})
	sibling := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/shortcuts", "sibling", []targetprofile.PackageFile{{
		SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys", Mode: 0o644,
		Bytes: []byte(`{"global":{"independent":{"key":"alt+i"}}}`),
	}})
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{updated, sibling}); err != nil {
		t.Fatalf("commit sibling after aggregate conflict: %v", err)
	}
	assertPlacePublishFile(t, filepath.Join(fixture.root, "mods", "sample", "guide.md"), []byte("installed\n"), 0o644)
	gotAggregate, err := os.ReadFile(aggregatePath)
	if err != nil || !bytes.Contains(gotAggregate, []byte(`"old":{"key":"alt+o"}`)) ||
		!bytes.Contains(gotAggregate, []byte(`"new":{"key":"user"}`)) ||
		!bytes.Contains(gotAggregate, []byte(`"independent":{"key":"alt+i"}`)) ||
		bytes.Contains(gotAggregate, []byte(`"new":{"key":"alt+n"}`)) {
		t.Fatalf("aggregate after refusal and sibling install = %s, %v", gotAggregate, err)
	}
	owner, snapshot := openPlacePublishOwnership(t, fixture)
	projection, err := owner.PlaceFromSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	packages := make(map[string]bool)
	entries := make(map[string]bool)
	for _, pkg := range projection.Packages {
		packages[pkg.Name] = true
	}
	for _, entry := range projection.ProfileEntries {
		entries[entry.Entry.Key] = true
	}
	if !packages["sample"] || !packages["sibling"] || entries["old"] != true ||
		entries["independent"] != true || entries["new"] {
		t.Fatalf("projection after aggregate refusal = %#v", projection)
	}
}

// spec: target-profile-place/an-installed-package-keeps-its-projection-on-conflict
func TestCommitPlaceAggregateRefusalPreservesPriorOwner(t *testing.T) {
	fixture := newApprovedPlaceAggregateFixture(t)
	ownerPackage := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/mod", "owner-a", []targetprofile.PackageFile{
		{SourcePath: "payload/guide.md", DestinationPath: "mods/owner-a/guide.md", Mode: 0o644, Bytes: []byte("owner A\n")},
		{SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys", Mode: 0o644,
			Bytes: []byte(`{"global":{"shared":{"key":"alt+a"}}}`)},
	})
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{ownerPackage}); err != nil {
		t.Fatalf("install prior aggregate owner: %v", err)
	}
	aggregatePath := filepath.Join(fixture.root, "keys.json")
	beforeBytes, err := os.ReadFile(aggregatePath)
	if err != nil {
		t.Fatal(err)
	}
	ownerStore, snapshot := openPlacePublishOwnership(t, fixture)
	before, err := ownerStore.PlaceFromSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}

	claimant := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/mod", "owner-b", []targetprofile.PackageFile{
		{SourcePath: "payload/guide.md", DestinationPath: "mods/owner-b/guide.md", Mode: 0o644, Bytes: []byte("owner B\n")},
		{SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys", Mode: 0o644,
			Bytes: []byte(`{"global":{"shared":{"key":"alt+b"}}}`)},
	})
	result, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{claimant})
	if err != nil {
		t.Fatalf("commit conflicting aggregate claimant: %v", err)
	}
	if !strings.Contains(strings.Join(result.Warnings, "\n"), "target.place.aggregate-conflict") {
		t.Fatalf("conflicting claimant warnings = %v", result.Warnings)
	}
	afterBytes, err := os.ReadFile(aggregatePath)
	if err != nil || !bytes.Equal(afterBytes, beforeBytes) {
		t.Fatalf("aggregate bytes changed after refused claimant: %s, %v", afterBytes, err)
	}
	if _, err := os.Stat(filepath.Join(fixture.root, "mods", "owner-b", "guide.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused claimant file exists: %v", err)
	}
	ownerStore, snapshot = openPlacePublishOwnership(t, fixture)
	after, err := ownerStore.PlaceFromSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Packages) != 1 || after.Packages[0].Name != "owner-a" ||
		!reflect.DeepEqual(after.ProfileEntries, before.ProfileEntries) {
		t.Fatalf("ownership after refused claimant = %#v; before = %#v", after, before)
	}
}

// spec: target-profile-aggregates/edited-or-deleted-cede-entry-is-preserved-and-not-re-added-on-later-sync
func TestCommitPlaceAggregateDropLastFragment(t *testing.T) {
	fixture := newApprovedPlaceAggregateFixture(t)
	unrelatedPath := filepath.Join(fixture.root, "unrelated.txt")
	if err := os.WriteFile(unrelatedPath, []byte("keep unrelated bytes\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	initial := resolvedPlacePackageForPublishWithFiles(t, fixture, []targetprofile.PackageFile{
		{SourcePath: "payload/guide.md", DestinationPath: "mods/sample/guide.md", Mode: 0o644, Bytes: []byte("guide\n")},
		{SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys", Mode: 0o644,
			Bytes: []byte(`{"global":{"keep":{"key":"alt+k"},"edited":{"key":"alt+e"},"deleted":{"key":"alt+d"}}}`)},
	})
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{initial}); err != nil {
		t.Fatalf("install mixed aggregate package: %v", err)
	}
	aggregatePath := filepath.Join(fixture.root, "keys.json")
	if err := os.WriteFile(aggregatePath, []byte(`{"global":{"keep":{"key":"alt+k"},"edited":{"key":"user"},"user":{"key":"alt+u"}}}`), 0o640); err != nil {
		t.Fatal(err)
	}
	withoutFragments := resolvedPlacePackageForPublishWithFiles(t, fixture, []targetprofile.PackageFile{{
		SourcePath: "payload/guide.md", DestinationPath: "mods/sample/guide.md", Mode: 0o644, Bytes: []byte("guide updated\n"),
	}})
	result, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{withoutFragments})
	if err != nil {
		t.Fatalf("upgrade mixed package without aggregate fragments: %v", err)
	}
	if !slices.Contains(result.Changed, "keys.json") {
		t.Fatalf("dropping last fragment did not reconcile keys.json: %v", result.Changed)
	}
	afterDrop, err := os.ReadFile(aggregatePath)
	if err != nil || bytes.Contains(afterDrop, []byte(`"keep"`)) ||
		!bytes.Contains(afterDrop, []byte(`"edited":{"key":"user"}`)) ||
		!bytes.Contains(afterDrop, []byte(`"user":{"key":"alt+u"}`)) {
		t.Fatalf("aggregate after dropping last fragment = %s, %v", afterDrop, err)
	}
	ownerStore, snapshot := openPlacePublishOwnership(t, fixture)
	projection, err := ownerStore.PlaceFromSnapshot(snapshot)
	if err != nil || len(projection.ProfileEntries) != 0 || len(projection.CededProfileEntries) != 2 {
		t.Fatalf("ownership after dropping last fragment = %#v, %v", projection, err)
	}
	tombstones := make(map[string]bool, len(projection.CededProfileEntries))
	for _, entry := range projection.CededProfileEntries {
		tombstones[entry.File+"/"+entry.Container+"/"+entry.Key] = true
	}
	if !tombstones["keys.json/global/edited"] || !tombstones["keys.json/global/deleted"] {
		t.Fatalf("drop-last-fragment tombstones = %#v", projection.CededProfileEntries)
	}
	if got, err := os.ReadFile(unrelatedPath); err != nil || string(got) != "keep unrelated bytes\n" {
		t.Fatalf("unrelated bytes changed after dropping fragments: %q, %v", got, err)
	}

	reintroduced := resolvedPlacePackageForPublishWithFiles(t, fixture, []targetprofile.PackageFile{
		{SourcePath: "payload/guide.md", DestinationPath: "mods/sample/guide.md", Mode: 0o644, Bytes: []byte("guide restored\n")},
		{SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys", Mode: 0o644,
			Bytes: []byte(`{"global":{"keep":{"key":"alt+k"},"edited":{"key":"alt+e"},"deleted":{"key":"alt+d"}}}`)},
	})
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{reintroduced}); err != nil {
		t.Fatalf("reintroduce aggregate fragments: %v", err)
	}
	readdedBytes, err := os.ReadFile(aggregatePath)
	if err != nil || !bytes.Contains(readdedBytes, []byte(`"keep":{"key":"alt+k"}`)) ||
		!bytes.Contains(readdedBytes, []byte(`"edited":{"key":"user"}`)) ||
		bytes.Contains(readdedBytes, []byte(`"deleted"`)) ||
		!bytes.Contains(readdedBytes, []byte(`"user":{"key":"alt+u"}`)) {
		t.Fatalf("aggregate after reintroducing fragments = %s, %v", readdedBytes, err)
	}
	ownerStore, snapshot = openPlacePublishOwnership(t, fixture)
	projection, err = ownerStore.PlaceFromSnapshot(snapshot)
	if err != nil || len(projection.ProfileEntries) != 1 || projection.ProfileEntries[0].Entry.Key != "keep" {
		t.Fatalf("ownership after reintroducing fragments = %#v, %v", projection, err)
	}
	if got, err := os.ReadFile(unrelatedPath); err != nil || string(got) != "keep unrelated bytes\n" {
		t.Fatalf("unrelated bytes changed after reintroducing fragments: %q, %v", got, err)
	}
}

// spec: target-profile-aggregates/fragment-only-package-imports-and-materializes-without-placed-files
func TestCommitPlaceRetainsFragmentOnlyDependencyEdges(t *testing.T) {
	profileBytes := placePublishAggregateProfile()
	profileBytes = []byte(strings.Replace(string(profileBytes),
		"shortcuts: {deliver: place, aggregates: [keys]}}",
		"shortcuts: {deliver: place, aggregates: [keys]}, layout: {deliver: place, into: [layouts/]}}",
		1))
	fixture := newPlaceAdmissionFixtureWithProfile(t, profileBytes)
	setPlacePublishEnvironment(t, fixture)
	if err := targetprofile.RecordApproval(fixture.binding); err != nil {
		t.Fatal(err)
	}
	shortcuts := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/shortcuts", "shortcut", []targetprofile.PackageFile{{
		SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys", Mode: 0o644,
		Bytes: []byte(`{"global":{"binding":{"key":"alt+s"}}}`),
	}})
	layout := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/layout", "layout", []targetprofile.PackageFile{{
		SourcePath: "payload/layout.yaml", DestinationPath: "layouts/layout.yaml", Mode: 0o644,
		Bytes: []byte("layout\n"),
	}})
	layout.Revision.Requires = `[{"kind":"invented-app/shortcuts","name":"shortcut"}]`
	shortcutsID := placePackageID(shortcuts.Entry.URL, shortcuts.Revision.Coordinate)
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{layout, shortcuts}); err != nil {
		t.Fatalf("commit layout with fragment-only prerequisite: %v", err)
	}
	owner, snapshot := openPlacePublishOwnership(t, fixture)
	projection, err := owner.PlaceFromSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	foundLayout, foundShortcut := false, false
	for _, pkg := range projection.Packages {
		switch pkg.Name {
		case "layout":
			foundLayout = true
			if len(pkg.Requires) != 1 || pkg.Requires[0] != shortcutsID {
				t.Fatalf("layout prerequisite edge = %v, want fragment-only package %s", pkg.Requires, shortcutsID)
			}
		case "shortcut":
			foundShortcut = len(pkg.Files) == 0
		}
	}
	if !foundLayout || !foundShortcut {
		t.Fatalf("fragment-only dependency projection = %#v", projection.Packages)
	}
}

// spec: target-profile-aggregates/missing-or-corrupt-ownership-state-fails-closed-for-profile-aggregates
func TestCommitPlaceRejectsCorruptAggregateOwnershipProof(t *testing.T) {
	fixture := newApprovedPlaceAggregateFixture(t)
	pkg := resolvedPlacePackageForPublishWithFiles(t, fixture, []targetprofile.PackageFile{
		{SourcePath: "payload/guide.md", DestinationPath: "mods/sample/guide.md", Mode: 0o644, Bytes: []byte("installed\n")},
		{SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys", Mode: 0o644,
			Bytes: []byte(`{"global":{"binding":{"key":"alt+x"}}}`)},
	})
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{pkg}); err != nil {
		t.Fatalf("seed aggregate ownership: %v", err)
	}
	owner, _ := openPlacePublishOwnership(t, fixture)
	stateBefore, err := os.ReadFile(owner.StateFile())
	if err != nil {
		t.Fatal(err)
	}
	aggregateBefore, err := os.ReadFile(filepath.Join(fixture.root, "keys.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, damage := range []string{"traversal", "duplicate", "active-and-ceded"} {
		t.Run(damage, func(t *testing.T) {
			var record ownership.Record
			if err := json.Unmarshal(stateBefore, &record); err != nil {
				t.Fatal(err)
			}
			switch damage {
			case "traversal":
				file := record.Files["keys.json"]
				delete(record.Files, "keys.json")
				record.Files["../keys.json"] = file
			case "duplicate":
				file := record.Files["keys.json"]
				file.Entries = append(file.Entries, file.Entries[0])
				record.Files["keys.json"] = file
			case "active-and-ceded":
				entry := record.Files["keys.json"].Entries[0]
				record.CededProfileEntries = append(record.CededProfileEntries, ownership.CededProfileEntry{
					PackageID: entry.Resource, File: "keys.json", Container: entry.Container, Key: entry.Key,
				})
			}
			corrupt, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(owner.StateFile(), corrupt, 0o600); err != nil {
				t.Fatal(err)
			}
			independent := resolvedPlacePackageNamedForPublish(t, fixture, "independent", []targetprofile.PackageFile{{
				SourcePath: "payload/independent.md", DestinationPath: "mods/independent/guide.md",
				Mode: 0o644, Bytes: []byte("independent package\n"),
			}})
			if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
				[]marketplace.ResolvedPlacePackage{pkg, independent}); !errors.Is(err, ownership.ErrStateCorrupt) {
				t.Fatalf("sync with corrupt aggregate proof = %v, want ownership corruption", err)
			}
			aggregateAfter, aggregateErr := os.ReadFile(filepath.Join(fixture.root, "keys.json"))
			stateAfter, stateErr := os.ReadFile(owner.StateFile())
			_, independentErr := os.Lstat(filepath.Join(fixture.root, "mods", "independent", "guide.md"))
			if aggregateErr != nil || stateErr != nil || !bytes.Equal(aggregateAfter, aggregateBefore) ||
				!bytes.Equal(stateAfter, corrupt) || !errors.Is(independentErr, fs.ErrNotExist) {
				t.Fatalf("corrupt ownership refusal changed aggregate/state or wrote sibling: aggregate=%v state=%v independent=%v",
					aggregateErr, stateErr, independentErr)
			}
			if err := os.WriteFile(owner.StateFile(), stateBefore, 0o600); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// spec: target-profile-aggregates/missing-or-corrupt-ownership-state-fails-closed-for-profile-aggregates
func TestCommitPlaceMissingAggregateHistoryRefusesUnmanagedCollision(t *testing.T) {
	fixture := newPlaceAdmissionFixtureWithProfile(t, placePublishTwoAggregateProfile())
	setPlacePublishEnvironment(t, fixture)
	if err := targetprofile.RecordApproval(fixture.binding); err != nil {
		t.Fatal(err)
	}
	packageWithCollision := resolvedPlacePackageForPublishWithFiles(t, fixture, []targetprofile.PackageFile{
		{SourcePath: "payload/guide.md", DestinationPath: "mods/sample/guide.md", Mode: 0o644, Bytes: []byte("installed\n")},
		placePublishAggregateFile("keys", []byte(`{"global":{"binding":{"key":"alt+x"}}}`)),
	})
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{packageWithCollision}); err != nil {
		t.Fatalf("seed aggregate ownership: %v", err)
	}
	owner, _ := openPlacePublishOwnership(t, fixture)
	guidePath := filepath.Join(fixture.root, "mods", "sample", "guide.md")
	guideBefore, err := os.ReadFile(guidePath)
	if err != nil {
		t.Fatal(err)
	}
	statePath := owner.StateFile()
	if err := os.Rename(statePath, statePath+".saved"); err != nil {
		t.Fatalf("move ownership state aside: %v", err)
	}
	keysPath := filepath.Join(fixture.root, "keys.json")
	keysBefore, err := os.ReadFile(keysPath)
	if err != nil {
		t.Fatal(err)
	}
	sibling := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/shortcuts", "sibling",
		[]targetprofile.PackageFile{placePublishAggregateFile("programs", []byte(`{"programs":{"editor":{"command":"ed"}}}`))})
	if err := os.Mkdir(statePath, 0o700); err != nil {
		t.Fatalf("create unreadable ownership state leaf: %v", err)
	}
	programsPath := filepath.Join(fixture.root, "programs.json")
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{packageWithCollision, sibling}); !errors.Is(err, dependencytxn.ErrUnsafePath) {
		t.Fatalf("sync with non-regular aggregate history = %v, want unsafe-path refusal", err)
	}
	keysAfterUnsafe, keysErr := os.ReadFile(keysPath)
	guideAfterUnsafe, guideErr := os.ReadFile(guidePath)
	_, programsErr := os.Lstat(programsPath)
	stateInfo, stateErr := os.Stat(statePath)
	if keysErr != nil || !bytes.Equal(keysAfterUnsafe, keysBefore) ||
		guideErr != nil || !bytes.Equal(guideAfterUnsafe, guideBefore) ||
		!errors.Is(programsErr, fs.ErrNotExist) || stateErr != nil || !stateInfo.IsDir() {
		t.Fatalf("non-regular-history refusal changed files or state leaf: keys=%v guide=%v programs=%v state=%v",
			keysErr, guideErr, programsErr, stateErr)
	}
	if err := os.Remove(statePath); err != nil {
		t.Fatalf("remove unreadable ownership state leaf: %v", err)
	}
	result, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{packageWithCollision, sibling})
	if err != nil {
		t.Fatalf("sync with missing aggregate history: %v", err)
	}
	collisionID := placePackageID(packageWithCollision.Entry.URL, packageWithCollision.Revision.Coordinate)
	if !slices.ContainsFunc(result.Warnings, func(warning string) bool {
		return strings.Contains(warning, "target.place.aggregate-conflict") && strings.Contains(warning, collisionID)
	}) {
		t.Fatalf("missing-history sync omitted collision diagnostic: %v", result.Warnings)
	}
	keysAfter, keysErr := os.ReadFile(keysPath)
	programsAfter, programsErr := os.ReadFile(filepath.Join(fixture.root, "programs.json"))
	guideAfter, guideErr := os.ReadFile(guidePath)
	var programEntries map[string]map[string]map[string]string
	if programsErr == nil {
		programsErr = json.Unmarshal(programsAfter, &programEntries)
	}
	if keysErr != nil || programsErr != nil || !bytes.Equal(keysAfter, keysBefore) ||
		guideErr != nil || !bytes.Equal(guideAfter, guideBefore) ||
		programEntries["programs"]["editor"]["command"] != "ed" {
		t.Fatalf("missing-history sync changed colliding files or failed sibling publication: keys=%v programs=%v guide=%v",
			keysErr, programsErr, guideErr)
	}
	owner, snapshot := openPlacePublishOwnership(t, fixture)
	projection, err := owner.PlaceFromSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	siblingID := placePackageID(sibling.Entry.URL, sibling.Revision.Coordinate)
	if len(projection.Packages) != 1 || projection.Packages[0].ID != siblingID ||
		len(projection.ProfileEntries) != 1 || projection.ProfileEntries[0].File != "programs.json" ||
		projection.ProfileEntries[0].Entry.Resource != siblingID || projection.ProfileEntries[0].Entry.Key != "editor" {
		t.Fatalf("missing-history ownership projection = %#v; want only the independent sibling", projection)
	}
}

func TestNormalizePlaceAggregateProjectionSortsEntries(t *testing.T) {
	projection := ownership.PlaceProjection{ProfileEntries: []ownership.ProfileEntry{
		{File: "programs.json", Entry: ownership.Entry{Container: "programs", Key: "editor"}},
		{File: "keys.json", Entry: ownership.Entry{Container: "mod:terminal", Key: "b"}},
		{File: "keys.json", Entry: ownership.Entry{Container: "global", Key: "z"}},
		{File: "keys.json", Entry: ownership.Entry{Container: "global", Key: "a"}},
	}}
	got := normalizePlaceProjection(projection)
	var order []string
	for _, entry := range got.ProfileEntries {
		order = append(order, entry.File+"/"+entry.Entry.Container+"/"+entry.Entry.Key)
	}
	want := []string{
		"keys.json/global/a",
		"keys.json/global/z",
		"keys.json/mod:terminal/b",
		"programs.json/programs/editor",
	}
	if !slices.Equal(order, want) {
		t.Fatalf("normalized profile-entry order = %v, want %v", order, want)
	}
}

// spec: target-profile-aggregates/fragment-only-package-imports-and-materializes-without-placed-files
func TestPreparePlaceChangesWithTwoAggregatesIsSteady(t *testing.T) {
	profileBytes := placePublishTwoAggregateProfile()
	fixture := newPlaceAdmissionFixtureWithProfile(t, profileBytes)
	setPlacePublishEnvironment(t, fixture)
	if err := targetprofile.RecordApproval(fixture.binding); err != nil {
		t.Fatal(err)
	}
	pkg := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/shortcuts", "sample", []targetprofile.PackageFile{
		placePublishAggregateFile("keys", []byte(`{"global":{"binding":{"key":"alt+x"}}}`)),
		placePublishAggregateFile("programs", []byte(`{"programs":{"editor":{"command":"ed"}}}`)),
	})
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{pkg}); err != nil {
		t.Fatalf("publish two aggregate files: %v", err)
	}
	owner, _ := openPlacePublishOwnership(t, fixture)
	stateBefore, err := os.ReadFile(owner.StateFile())
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := preparePlaceChanges(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{pkg}, false, nil, false)
	if err != nil || prepared.changed {
		t.Fatalf("steady aggregate preparation changed=%v, err=%v", prepared.changed, err)
	}
	stateAfter, err := os.ReadFile(owner.StateFile())
	if err != nil || !bytes.Equal(stateAfter, stateBefore) {
		t.Fatalf("steady preparation changed ownership bytes: read err=%v", err)
	}
}

func TestPlanPlaceAggregateRemovalRejectsMalformedRetiringPackage(t *testing.T) {
	fixture := newPlaceAdmissionFixtureWithProfile(t, placePublishTwoAggregateProfile())
	setPlacePublishEnvironment(t, fixture)
	if err := targetprofile.RecordApproval(fixture.binding); err != nil {
		t.Fatal(err)
	}
	keysPath := filepath.Join(fixture.root, "keys.json")
	programsPath := filepath.Join(fixture.root, "programs.json")
	if err := os.WriteFile(keysPath, []byte(`{"global":{"unmanaged":{"key":"alt+u"}}}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(programsPath, []byte(`{"programs":{"unmanaged":{"command":"shell"}}}`), 0o640); err != nil {
		t.Fatal(err)
	}
	retiring := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/shortcuts", "retiring",
		[]targetprofile.PackageFile{placePublishAggregateFile("keys", []byte(`{"global":{"binding":{"key":"alt+x"}}}`))})
	retained := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/shortcuts", "retained",
		[]targetprofile.PackageFile{placePublishAggregateFile("programs", []byte(`{"programs":{"editor":{"command":"ed"}}}`))})
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{retiring, retained}); err != nil {
		t.Fatalf("publish aggregate packages: %v", err)
	}
	owner, snapshot := openPlacePublishOwnership(t, fixture)
	installed, err := owner.PlaceFromSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	retainedID := placePackageID(retained.Entry.URL, retained.Revision.Coordinate)
	selected := map[string]struct{}{retainedID: {}}
	root, err := fsboundary.OpenDir(fixture.root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Errorf("close target root: %v", err)
		}
	}()
	keysValid, err := os.ReadFile(keysPath)
	if err != nil {
		t.Fatal(err)
	}
	programsValid, err := os.ReadFile(programsPath)
	if err != nil {
		t.Fatal(err)
	}
	stateBefore, err := os.ReadFile(owner.StateFile())
	if err != nil {
		t.Fatal(err)
	}
	backupsBefore, err := owner.SafetyBackups("keys.json")
	if err != nil || len(backupsBefore) == 0 {
		t.Fatalf("keys safety backups = %d, err=%v", len(backupsBefore), err)
	}
	backupBytesBefore, err := backupsBefore[0].RawBytes()
	if err != nil {
		t.Fatal(err)
	}
	plan := func() (placeRetirementPlan, error) {
		return planPlaceDeselection(context.Background(), root, installed, fixture.identity, selected)
	}

	t.Run("malformed retiring aggregate refuses without mutation", func(t *testing.T) {
		defer func() {
			if err := os.WriteFile(keysPath, keysValid, 0o640); err != nil {
				t.Errorf("restore valid keys aggregate: %v", err)
			}
		}()
		malformed := []byte(`{"global":`)
		if err := os.WriteFile(keysPath, malformed, 0o640); err != nil {
			t.Fatal(err)
		}
		if _, err := plan(); err == nil {
			t.Fatal("retirement accepted malformed aggregate proof")
		}
		keysAfter, keysErr := os.ReadFile(keysPath)
		programsAfter, programsErr := os.ReadFile(programsPath)
		stateAfter, stateErr := os.ReadFile(owner.StateFile())
		backupsAfter, backupErr := owner.SafetyBackups("keys.json")
		if keysErr != nil || programsErr != nil || stateErr != nil ||
			!bytes.Equal(keysAfter, malformed) || !bytes.Equal(programsAfter, programsValid) ||
			!bytes.Equal(stateAfter, stateBefore) || backupErr != nil ||
			len(backupsAfter) != len(backupsBefore) || len(backupsAfter) == 0 {
			t.Fatalf("malformed aggregate refusal changed files, state, or backups: keys=%v programs=%v state=%v backups=%v",
				keysErr, programsErr, stateErr, backupErr)
		}
		backupBytesAfter, err := backupsAfter[0].RawBytes()
		if err != nil || !bytes.Equal(backupBytesAfter, backupBytesBefore) {
			t.Fatalf("malformed aggregate refusal changed safety backup: %v", err)
		}
		if err := os.WriteFile(keysPath, keysValid, 0o640); err != nil {
			t.Fatalf("restore valid keys aggregate: %v", err)
		}
		if _, err := plan(); err != nil {
			t.Fatalf("retirement after restoring valid aggregate: %v", err)
		}
	})

	t.Run("malformed retained aggregate does not block retirement", func(t *testing.T) {
		if err := os.WriteFile(programsPath, []byte(`{"programs":`), 0o640); err != nil {
			t.Fatal(err)
		}
		planned, err := plan()
		if err != nil {
			t.Fatalf("retire sibling with malformed retained aggregate: %v", err)
		}
		if len(planned.Projection.Packages) != 1 || planned.Projection.Packages[0].ID != retainedID ||
			len(planned.Projection.ProfileEntries) != 1 ||
			planned.Projection.ProfileEntries[0].File != "programs.json" {
			t.Fatalf("retained package projection after sibling retirement = %#v", planned.Projection)
		}
	})
}

func placePublishAggregateProfile() []byte {
	return []byte(strings.Replace(
		placeAdmissionProfileYAML,
		"kinds: {mod: {deliver: place, into: [mods/]}}",
		"aggregates: {keys: {file: keys.json, format: json, fragment: payload/keys.json, containers: [global], on_edit: cede}}\n"+
			"kinds: {mod: {deliver: place, into: [mods/], aggregates: [keys]}, shortcuts: {deliver: place, aggregates: [keys]}}",
		1,
	))
}

func placePublishTwoAggregateProfile() []byte {
	profile := string(placePublishAggregateProfile())
	profile = strings.Replace(profile,
		"containers: [global], on_edit: cede}}\n",
		"containers: [global], on_edit: cede}, programs: {file: programs.json, format: json, "+
			"fragment: payload/programs.json, containers: [programs], on_edit: restore}}\n",
		1,
	)
	profile = strings.Replace(profile, "shortcuts: {deliver: place, aggregates: [keys]}",
		"shortcuts: {deliver: place, aggregates: [keys, programs]}", 1)
	return []byte(profile)
}

func placePublishAggregateFile(name string, data []byte) targetprofile.PackageFile {
	filename := name + ".json"
	return targetprofile.PackageFile{
		SourcePath: "payload/" + filename, DestinationPath: filename,
		Aggregate: name, Mode: 0o644, Bytes: data,
	}
}

func newApprovedPlaceAggregateFixture(t *testing.T) placeAdmissionFixture {
	t.Helper()
	fixture := newPlaceAdmissionFixtureWithProfile(t, placePublishAggregateProfile())
	setPlacePublishEnvironment(t, fixture)
	if err := targetprofile.RecordApproval(fixture.binding); err != nil {
		t.Fatal(err)
	}
	return fixture
}

// spec: target-profile-aggregates/fragment-only-package-imports-and-materializes-without-placed-files
func TestPreviewLocalPlaceImportReportsOnlyNewAggregateClaims(t *testing.T) {
	profile := placePublishAggregateProfile()
	fixture := newApprovedPlaceAggregateFixture(t)
	source := t.TempDir()
	if err := os.MkdirAll(filepath.Join(source, "payload"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "payload", "keys.json"),
		[]byte(`{"global":{"binding":{"key":"alt+x"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := []byte(`apiVersion: agent-marketplace.io/resource-import/v1
adapter_id: invented-app
kind: invented-app/shortcuts
name: sample-shortcuts
fragments:
  - aggregate: keys
    source_path: payload/keys.json
`)
	imported, err := targetprofile.ImportLocalPackage(profile, source, manifest,
		targetprofile.PackageLimits{FileCount: 64, FileBytes: 1 << 20, TotalBytes: 4 << 20})
	if err != nil {
		t.Fatalf("import local aggregate package: %v", err)
	}
	preview, err := PreviewLocalPlaceImport(fixture.root, imported)
	if err != nil || len(preview.Conflicts) != 0 || len(preview.OwnershipChanges) != 1 ||
		preview.OwnershipChanges[0].DestinationPath != "keys.json" ||
		preview.OwnershipChanges[0].Action != "claim" {
		t.Fatalf("new aggregate preview = %#v, %v; want one predicted claim", preview, err)
	}
	pkg := resolvedPlacePackageKindForPublish(t, fixture, imported.Kind, imported.Name, imported.Files)
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, profile, fixture.env,
		[]marketplace.ResolvedPlacePackage{pkg}); err != nil {
		t.Fatalf("install aggregate package: %v", err)
	}
	preview, err = PreviewLocalPlaceImport(fixture.root, imported)
	if err != nil || len(preview.Conflicts) != 0 || len(preview.OwnershipChanges) != 0 {
		t.Fatalf("unchanged aggregate preview = %#v, %v; want no new claims", preview, err)
	}
}

// spec: backup-recovery/interrupted-aggregate-publication-recovers-cleanly-without-read-only-replay
func TestPlaceAggregateBackupRetentionFollowsPublication(t *testing.T) {
	profile := placePublishAggregateProfile()
	fixture := newApprovedPlaceAggregateFixture(t)
	aggregatePath := filepath.Join(fixture.root, "keys.json")
	preflight := []byte("{\n  \"global\": {\"user\": {\"key\": \"alt+u\"}}\n}\n")
	owner, beforeSnapshot := openPlacePublishOwnership(t, fixture)
	for i := 0; i < ownership.SafetyBackupRetention; i++ {
		raw := []byte{byte('a' + i)}
		if err := os.WriteFile(aggregatePath, raw, 0o640); err != nil {
			t.Fatal(err)
		}
		if _, err := owner.BackupOnly("keys.json", aggregatePath, ownership.ReasonSync); err != nil {
			t.Fatalf("seed safety backup %d: %v", i, err)
		}
	}
	if err := os.WriteFile(aggregatePath, preflight, 0o640); err != nil {
		t.Fatal(err)
	}
	beforeBackups, beforeRaw := retainedPlaceAggregateBackups(t, owner)
	pkg := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/shortcuts", "sample", []targetprofile.PackageFile{{
		SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys", Mode: 0o644,
		Bytes: []byte(`{"global":{"binding":{"key":"alt+x"}}}`),
	}})
	prepared, err := preparePlaceUpserts(context.Background(), fixture.binding, profile, fixture.env,
		[]marketplace.ResolvedPlacePackage{pkg})
	if err != nil || prepared.aggregateGenerations["keys.json"] !=
		(dependencytxn.Generation{Exists: true, Digest: dependencytxn.Digest(preflight)}) {
		t.Fatalf("prepared aggregate generation = %#v, err=%v", prepared.aggregateGenerations, err)
	}
	if _, err := dependencytxn.CommitPlace(context.Background(), prepared.stateDir, prepared.plan); !errors.Is(err, dependencytxn.ErrUnsafePath) {
		t.Fatalf("aggregate commit without safety callbacks = %v, want fail-closed refusal", err)
	}
	if err := dependencytxn.CheckPending(prepared.stateDir); err != nil {
		t.Fatalf("callback refusal left a journal: %v", err)
	}
	external := []byte(`{"global":{"user":{"key":"changed-after-prepare"}}}`)
	if err := os.WriteFile(aggregatePath, external, 0o640); err != nil {
		t.Fatal(err)
	}
	err = packagegen.WithPackagesLock(context.Background(), func() error {
		if err := publishPlaceAggregateGenerationsUnderPackagesLock(prepared.aggregatePlanGenerations); err != nil {
			return err
		}
		_, err := dependencytxn.CommitPlace(context.Background(), prepared.stateDir, prepared.plan, ownership.PlaceSafetyBackupOption())
		return err
	})
	if !errors.Is(err, dependencytxn.ErrGenerationConflict) {
		t.Fatalf("late aggregate generation refusal = %v, want ErrGenerationConflict", err)
	}
	afterBackups, afterRaw := retainedPlaceAggregateBackups(t, owner)
	if !slices.Equal(afterBackups, beforeBackups) || !reflect.DeepEqual(afterRaw, beforeRaw) {
		t.Fatalf("refused aggregate write changed retained backups: paths=%v want=%v", afterBackups, beforeBackups)
	}
	_, afterSnapshot := openPlacePublishOwnership(t, fixture)
	if !reflect.DeepEqual(afterSnapshot, beforeSnapshot) {
		t.Fatalf("refused aggregate write changed ownership snapshot: before=%#v after=%#v", beforeSnapshot, afterSnapshot)
	}

	if err := os.WriteFile(aggregatePath, preflight, 0o640); err != nil {
		t.Fatal(err)
	}
	err = packagegen.WithPackagesLock(context.Background(), func() error {
		if err := publishPlaceAggregateGenerationsUnderPackagesLock(prepared.aggregatePlanGenerations); err != nil {
			return err
		}
		_, err := dependencytxn.CommitPlace(context.Background(), prepared.stateDir, prepared.plan, ownership.PlaceSafetyBackupOption())
		return err
	})
	if err != nil {
		t.Fatalf("publish aggregate after restoring its expected generation: %v", err)
	}
	afterPublishPaths, afterPublishRaw := retainedPlaceAggregateBackups(t, owner)
	if len(afterPublishPaths) != ownership.SafetyBackupRetention ||
		!slices.Equal(afterPublishPaths[:len(afterPublishPaths)-1], beforeBackups[1:]) ||
		!bytes.Equal(afterPublishRaw[len(afterPublishRaw)-1], preflight) {
		t.Fatalf("published aggregate retention paths=%v raw=%q", afterPublishPaths, afterPublishRaw)
	}
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, profile, fixture.env,
		[]marketplace.ResolvedPlacePackage{pkg}); err != nil {
		t.Fatalf("no-op aggregate retry: %v", err)
	}
	afterNoopPaths, afterNoopRaw := retainedPlaceAggregateBackups(t, owner)
	if !slices.Equal(afterNoopPaths, afterPublishPaths) || !reflect.DeepEqual(afterNoopRaw, afterPublishRaw) {
		t.Fatalf("no-op aggregate retry changed retained backups: paths=%v", afterNoopPaths)
	}

	publishedBytes, err := os.ReadFile(aggregatePath)
	if err != nil {
		t.Fatal(err)
	}
	futureNow := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	futureOwner, err := ownership.Open(fixture.binding.CanonicalRoot,
		ownership.WithStateRoot(fixture.binding.CanonicalStateRoot),
		ownership.WithClock(func() time.Time {
			now := futureNow
			futureNow = futureNow.Add(time.Second)
			return now
		}))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < ownership.SafetyBackupRetention; i++ {
		if err := os.WriteFile(aggregatePath, []byte{byte('f' + i)}, 0o640); err != nil {
			t.Fatal(err)
		}
		if _, err := futureOwner.BackupOnly("keys.json", aggregatePath, ownership.ReasonSync); err != nil {
			t.Fatalf("seed future-dated backup %d: %v", i, err)
		}
	}
	if err := os.WriteFile(aggregatePath, publishedBytes, 0o640); err != nil {
		t.Fatal(err)
	}
	futurePaths, futureRaw := retainedPlaceAggregateBackups(t, futureOwner)
	if len(futurePaths) != ownership.SafetyBackupRetention {
		t.Fatalf("future-dated backups = %v, want %d", futurePaths, ownership.SafetyBackupRetention)
	}

	upgrade := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/shortcuts", "sample", []targetprofile.PackageFile{{
		SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys", Mode: 0o644,
		Bytes: []byte(`{"global":{"binding":{"key":"alt+y"}}}`),
	}})
	replay, err := preparePlaceUpserts(context.Background(), fixture.binding, profile, fixture.env,
		[]marketplace.ResolvedPlacePackage{upgrade})
	if err != nil {
		t.Fatalf("prepare aggregate recovery: %v", err)
	}
	_, beforeReplaySnapshot := openPlacePublishOwnership(t, fixture)
	crash := errors.New("stop after aggregate publish")
	err = packagegen.WithPackagesLock(context.Background(), func() error {
		if err := publishPlaceAggregateGenerationsUnderPackagesLock(replay.aggregatePlanGenerations); err != nil {
			return err
		}
		_, err := dependencytxn.CommitPlace(context.Background(), replay.stateDir, replay.plan,
			ownership.PlaceSafetyBackupOption(), dependencytxn.WithFaultHook(func(point dependencytxn.FaultPoint) error {
				if point.Stage == dependencytxn.FaultPlaceAfterPublish && point.Path == "keys.json" {
					return crash
				}
				return nil
			}))
		return err
	})
	if !errors.Is(err, crash) {
		t.Fatalf("interrupted aggregate publication = %v, want post-publish fault", err)
	}
	_, preRecoverySnapshot := openPlacePublishOwnership(t, fixture)
	beforeBlockedRecovery, err := os.ReadFile(aggregatePath)
	if err != nil {
		t.Fatal(err)
	}
	if dependencytxn.Digest(beforeBlockedRecovery) != replay.plan.Writes[0].Digest ||
		!reflect.DeepEqual(preRecoverySnapshot, beforeReplaySnapshot) {
		t.Fatal("post-publish crash did not preserve the new aggregate and old ownership record")
	}
	pendingBackups, pendingRaw := retainedPlaceAggregateBackups(t, futureOwner)
	if !slices.Equal(pendingBackups, futurePaths) || !reflect.DeepEqual(pendingRaw, futureRaw) {
		t.Fatalf("unacknowledged publication rotated retained backups: paths=%v want=%v", pendingBackups, futurePaths)
	}
	if err := dependencytxn.CheckPending(replay.stateDir); !errors.Is(err, dependencytxn.ErrRecoveryRequired) {
		t.Fatalf("post-publish journal check = %v, want recovery-required", err)
	}
	if err := dependencytxn.Recover(context.Background(), replay.stateDir); !errors.Is(err, dependencytxn.ErrRecoveryBlocked) {
		t.Fatalf("aggregate recovery without safety callbacks = %v, want fail-closed refusal", err)
	}
	if afterBlockedRecovery, readErr := os.ReadFile(aggregatePath); readErr != nil || !bytes.Equal(afterBlockedRecovery, beforeBlockedRecovery) {
		t.Fatalf("callback refusal changed aggregate: %s, %v", afterBlockedRecovery, readErr)
	}
	t.Setenv("HOME", fixture.env.Home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(fixture.env.Home, ".config"))
	t.Setenv("XDG_STATE_HOME", filepath.Dir(fixture.binding.CanonicalStateRoot))
	if stateDir, err := dependencytxn.StateDir(); err != nil || stateDir != replay.stateDir {
		t.Fatalf("materialize StateDir = %q, %v; want %q", stateDir, err, replay.stateDir)
	}
	if _, err := materialize.Run(context.Background(), fixture.env.Home, nil); err != nil {
		t.Fatalf("materialize recovery of aggregate publication: %v", err)
	}
	if err := dependencytxn.CheckPending(replay.stateDir); err != nil {
		t.Fatalf("materialize recovery left journal: %v", err)
	}
	recoveredBytes, err := os.ReadFile(aggregatePath)
	if err != nil || dependencytxn.Digest(recoveredBytes) != replay.plan.Writes[0].Digest {
		t.Fatalf("materialized aggregate = %q, %v", recoveredBytes, err)
	}
	recoveredOwner, recoveredSnapshot := openPlacePublishOwnership(t, fixture)
	recoveredProjection, err := recoveredOwner.PlaceFromSnapshot(recoveredSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	digestRecorded := false
	for _, entry := range recoveredProjection.ProfileEntries {
		digestRecorded = digestRecorded || entry.File == "keys.json" && entry.ContentDigest == ownership.Digest(recoveredBytes)
	}
	if !digestRecorded {
		t.Fatalf("materialize recovery did not advance keys.json ownership digest: %#v", recoveredProjection.ProfileEntries)
	}
	recoveredPaths, recoveredRaw := retainedPlaceAggregateBackups(t, futureOwner)
	if len(recoveredPaths) != ownership.SafetyBackupRetention ||
		!slices.Equal(recoveredPaths, futurePaths) || !reflect.DeepEqual(recoveredRaw, futureRaw) {
		t.Fatalf("recovered aggregate retention paths=%v raw=%q", recoveredPaths, recoveredRaw)
	}
	if _, err := materialize.Run(context.Background(), fixture.env.Home, nil); err != nil {
		t.Fatalf("repeat materialize recovery: %v", err)
	}
	retriedPaths, retriedRaw := retainedPlaceAggregateBackups(t, futureOwner)
	if !slices.Equal(retriedPaths, recoveredPaths) || !reflect.DeepEqual(retriedRaw, recoveredRaw) {
		t.Fatalf("no-op recovery duplicated aggregate backup: paths=%v", retriedPaths)
	}
}

func retainedPlaceAggregateBackups(t *testing.T, owner *ownership.Store) ([]string, [][]byte) {
	t.Helper()
	backups, err := owner.SafetyBackups("keys.json")
	if err != nil {
		t.Fatal(err)
	}
	paths := make([]string, 0, len(backups))
	raw := make([][]byte, 0, len(backups))
	for _, backup := range backups {
		content, err := backup.RawBytes()
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, backup.Path)
		raw = append(raw, content)
	}
	return paths, raw
}

// spec: target-profile-import/refused-whole-package-preview-has-no-ownership-changes
// spec: target-profile-import/new-destination-paths-report-predicted-claims
func TestPreviewLocalPlaceImportScopesMalformedAggregateRefusal(t *testing.T) {
	profileBytes := placePublishAggregateProfile()
	fixture := newApprovedPlaceAggregateFixture(t)
	installed := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/mod", "sample", []targetprofile.PackageFile{
		{SourcePath: "payload/guide.md", DestinationPath: "mods/sample/guide.md", Mode: 0o644, Bytes: []byte("installed\n")},
		{SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys", Mode: 0o644,
			Bytes: []byte(`{"global":{"binding":{"key":"alt+x"}}}`)},
	})
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, profileBytes, fixture.env,
		[]marketplace.ResolvedPlacePackage{installed}); err != nil {
		t.Fatalf("install mixed mod package: %v", err)
	}
	aggregatePath := filepath.Join(fixture.root, "keys.json")
	if err := os.WriteFile(aggregatePath, []byte("{malformed"), 0o640); err != nil {
		t.Fatal(err)
	}
	stateStore, _ := openPlacePublishOwnership(t, fixture)
	stateBefore, err := os.ReadFile(stateStore.StateFile())
	if err != nil {
		t.Fatal(err)
	}
	aggregateBefore, err := os.ReadFile(aggregatePath)
	if err != nil {
		t.Fatal(err)
	}
	ordinaryBefore, err := os.ReadFile(filepath.Join(fixture.root, "mods", "sample", "guide.md"))
	if err != nil {
		t.Fatal(err)
	}
	importPackage := func(name, destination string) targetprofile.ImportedPackage {
		t.Helper()
		source := t.TempDir()
		if err := os.WriteFile(filepath.Join(source, "guide.md"), []byte("replacement\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		manifest := []byte(`apiVersion: agent-marketplace.io/resource-import/v1
adapter_id: invented-app
kind: invented-app/mod
name: ` + name + `
mappings:
  - source_path: guide.md
    destination_path: ` + destination + `
`)
		imported, err := targetprofile.ImportLocalPackage(profileBytes, source, manifest,
			targetprofile.PackageLimits{FileCount: 64, FileBytes: 1 << 20, TotalBytes: 4 << 20})
		if err != nil {
			t.Fatalf("import %s: %v", name, err)
		}
		return imported
	}

	replacement := importPackage("sample", "mods/sample/guide.md")
	preview, err := PreviewLocalPlaceImport(fixture.root, replacement)
	if err != nil || len(preview.Conflicts) != 1 || preview.Conflicts[0].Path != "keys.json" ||
		len(preview.OwnershipChanges) != 0 {
		t.Fatalf("malformed aggregate replacement preview = %#v, %v; want keys.json conflict and no transitions", preview, err)
	}
	unrelated := importPackage("other", "mods/other/guide.md")
	preview, err = PreviewLocalPlaceImport(fixture.root, unrelated)
	if err != nil || len(preview.Conflicts) != 0 || len(preview.OwnershipChanges) != 1 ||
		preview.OwnershipChanges[0].DestinationPath != "mods/other/guide.md" ||
		preview.OwnershipChanges[0].Action != "claim" {
		t.Fatalf("unrelated ordinary import preview = %#v, %v; want an independent claim", preview, err)
	}
	stateAfter, stateErr := os.ReadFile(stateStore.StateFile())
	aggregateAfter, aggregateErr := os.ReadFile(aggregatePath)
	ordinaryAfter, ordinaryErr := os.ReadFile(filepath.Join(fixture.root, "mods", "sample", "guide.md"))
	if stateErr != nil || aggregateErr != nil || ordinaryErr != nil ||
		!bytes.Equal(stateAfter, stateBefore) || !bytes.Equal(aggregateAfter, aggregateBefore) ||
		!bytes.Equal(ordinaryAfter, ordinaryBefore) {
		t.Fatalf("preview changed installed state: state=%v aggregate=%v ordinary=%v",
			stateErr, aggregateErr, ordinaryErr)
	}
}

// spec: target-profile-aggregates/fragment-only-package-imports-and-materializes-without-placed-files
func TestCommitPlaceNestedAggregateCreatesParent(t *testing.T) {
	profileBytes := []byte(strings.Replace(string(placePublishAggregateProfile()),
		"file: keys.json", "file: config/shared/keys.json", 1))
	fixture := newPlaceAdmissionFixtureWithProfile(t, profileBytes)
	setPlacePublishEnvironment(t, fixture)
	if err := targetprofile.RecordApproval(fixture.binding); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(fixture.root, "unrelated.txt")
	if err := os.WriteFile(unrelated, []byte("keep\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	pkg := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/shortcuts", "nested", []targetprofile.PackageFile{{
		SourcePath: "payload/keys.json", DestinationPath: "config/shared/keys.json", Aggregate: "keys",
		Mode: 0o644, Bytes: []byte(`{"global":{"binding":{"key":"alt+x"}}}`),
	}})
	prepared, err := preparePlaceUpserts(context.Background(), fixture.binding, profileBytes, fixture.env,
		[]marketplace.ResolvedPlacePackage{pkg})
	if err != nil {
		t.Fatalf("prepare nested aggregate: %v", err)
	}
	if _, exists := prepared.aggregateParents["config/shared/keys.json"]; exists {
		t.Fatal("prepare recorded a parent identity for a missing aggregate directory")
	}
	if _, err := os.Stat(filepath.Join(fixture.root, "config")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("prepare created aggregate parent directories: %v", err)
	}
	result, err := CommitPlaceUpserts(context.Background(), fixture.binding, profileBytes, fixture.env,
		[]marketplace.ResolvedPlacePackage{pkg})
	if err != nil {
		t.Fatalf("commit nested aggregate: %v", err)
	}
	aggregatePath := filepath.Join(fixture.root, "config", "shared", "keys.json")
	aggregateBytes, err := os.ReadFile(aggregatePath)
	var aggregate map[string]map[string]map[string]string
	if err == nil {
		err = json.Unmarshal(aggregateBytes, &aggregate)
	}
	if err != nil || aggregate["global"]["binding"]["key"] != "alt+x" {
		t.Fatalf("nested aggregate = %s, %v", aggregateBytes, err)
	}
	ownerStore, snapshot := openPlacePublishOwnership(t, fixture)
	backups, err := ownerStore.SafetyBackups("config/shared/keys.json")
	if err != nil || len(backups) != 1 || !backups[0].Manifest.PriorAbsent {
		t.Fatalf("nested aggregate absence backup = %#v, %v", backups, err)
	}
	projection, err := ownerStore.PlaceFromSnapshot(snapshot)
	if err != nil || len(projection.ProfileEntries) != 1 ||
		projection.ProfileEntries[0].File != "config/shared/keys.json" ||
		projection.ProfileEntries[0].Entry.Key != "binding" {
		t.Fatalf("nested aggregate ownership = %#v, %v", projection, err)
	}
	if got, err := os.ReadFile(unrelated); err != nil || string(got) != "keep\n" {
		t.Fatalf("unrelated file changed: %q, %v", got, err)
	}
	repeated, err := CommitPlaceUpserts(context.Background(), fixture.binding, profileBytes, fixture.env,
		[]marketplace.ResolvedPlacePackage{pkg})
	if err != nil || len(repeated.Changed) != 0 || len(result.Changed) == 0 {
		t.Fatalf("repeat nested aggregate commit = %#v, %v; want a no-op after publication", repeated, err)
	}
}

func TestPlaceDeselectionDoesNotRetireAnotherProfileRevision(t *testing.T) {
	profileBytes := placePublishAggregateProfile()
	fixture := newApprovedPlaceAggregateFixture(t)
	pkg := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/shortcuts", "sample", []targetprofile.PackageFile{{
		SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys", Mode: 0o644,
		Bytes: []byte(`{"global":{"binding":{"key":"alt+x"}}}`),
	}})
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, profileBytes, fixture.env,
		[]marketplace.ResolvedPlacePackage{pkg}); err != nil {
		t.Fatalf("install aggregate package: %v", err)
	}
	aggregatePath := filepath.Join(fixture.root, "keys.json")
	before, err := os.ReadFile(aggregatePath)
	if err != nil {
		t.Fatal(err)
	}
	newProfileBytes := bytes.Replace(profileBytes, []byte("label: Invented App"), []byte("label: Updated App"), 1)
	newIdentity := fixture.identity
	newIdentity.RevisionDigest = profileTestDigest(newProfileBytes)
	newProfile, err := targetprofile.Parse(newProfileBytes, newIdentity)
	if err != nil {
		t.Fatal(err)
	}
	newBinding, err := targetprofile.ResolveApprovalBinding(newProfile, newIdentity, fixture.env)
	if err != nil {
		t.Fatal(err)
	}
	if err := targetprofile.RecordApproval(newBinding); err != nil {
		t.Fatal(err)
	}
	if _, _, err := commitPlaceChanges(context.Background(), newBinding, newProfileBytes, fixture.env, nil, true, false); err != nil {
		t.Fatalf("deselect exact new profile revision: %v", err)
	}
	after, err := os.ReadFile(aggregatePath)
	if err != nil || !bytes.Equal(after, before) {
		t.Fatalf("aggregate from another profile revision changed: %s, %v", after, err)
	}
	owner, snapshot := openPlacePublishOwnership(t, fixture)
	projection, err := owner.PlaceFromSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if len(projection.Packages) != 1 || projection.Packages[0].Binding.ProfileIdentity != fixture.identity ||
		len(projection.ProfileEntries) != 1 {
		t.Fatalf("other profile projection after deselection = %#v", projection)
	}
}

func TestPlaceIndexedPrerequisiteIDs(t *testing.T) {
	endpoint := "https://market.example"
	coordinate := store.ResourceCoordinate{
		Marketplace: store.MarketplaceID("market-id"), Registry: store.RegistryID("tools-id"),
		Kind: "invented-app/layout", Name: "layout",
	}
	missing := coordinate
	missing.Kind, missing.Name = "invented-app/mod", "not-installed"
	raw := `[{"kind":"invented-app/mod","name":"not-installed"},{"kind":"invented-app/mod","name":"not-installed"}]`
	got, _, err := placeIndexedPrerequisiteDetails(endpoint, coordinate, raw)
	want := placePackageID(endpoint, missing)
	if err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("indexed prerequisites = %v, %v; want deduplicated missing package ID %s", got, err, want)
	}
	for _, empty := range []string{"", "[]", " \n [] \n"} {
		if got, _, err := placeIndexedPrerequisiteDetails(endpoint, coordinate, empty); err != nil || len(got) != 0 {
			t.Fatalf("empty requirements %q = %v, %v", empty, got, err)
		}
	}
	for _, test := range []struct {
		name, raw string
	}{
		{name: "null", raw: "null"},
		{name: "unknown field", raw: `[{"kind":"invented-app/mod","name":"mod","unexpected":true}]`},
		{name: "trailing value", raw: `[{"kind":"invented-app/mod","name":"mod"}] []`},
		{name: "cross-target", raw: `[{"kind":"other-app/mod","name":"mod"}]`},
		{name: "registry hint", raw: `[{"kind":"invented-app/mod","name":"mod","registry":"other"}]`},
		{name: "path hint", raw: `[{"kind":"invented-app/mod","name":"mod","path":"nested/mod"}]`},
		{name: "unknown kind", raw: `[{"kind":"skill","name":"mod"}]`},
		{name: "self dependency", raw: `[{"kind":"invented-app/layout","name":"layout"}]`},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, _, err := placeIndexedPrerequisiteDetails(endpoint, coordinate, test.raw); err == nil ||
				!strings.Contains(err.Error(), "marketplace.package.prerequisites-invalid") {
				t.Fatalf("invalid prerequisites %q error = %v", test.raw, err)
			}
		})
	}
}

// spec: target-profile-place/identical-unowned-file-refuses-the-package
func TestCommitPlaceUpsertsRequiresReceiptAndPublishes(t *testing.T) {
	t.Run("approval is required before writes", func(t *testing.T) {
		fixture := newPlaceAdmissionFixture(t)
		setPlacePublishEnvironment(t, fixture)
		pkg := resolvedPlacePackageForPublish(t, fixture)
		if result, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{pkg}); err == nil ||
			!strings.Contains(err.Error(), "target.approval.required") {
			t.Fatalf("CommitPlaceUpserts without receipt = %#v, %v", result, err)
		}
		if entries, err := os.ReadDir(fixture.root); err != nil || len(entries) != 0 {
			t.Fatalf("missing-receipt target root changed: %v, %v", entries, err)
		}
		if entries, err := os.ReadDir(fixture.state); err != nil || len(entries) != 0 {
			t.Fatalf("missing-receipt state root changed: %v, %v", entries, err)
		}
	})

	t.Run("unowned path is preserved", func(t *testing.T) {
		fixture := newPlaceAdmissionFixture(t)
		setPlacePublishEnvironment(t, fixture)
		if err := targetprofile.RecordApproval(fixture.binding); err != nil {
			t.Fatal(err)
		}
		targetPath := filepath.Join(fixture.root, "mods", "sample", "guide.md")
		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			t.Fatal(err)
		}
		userBytes := []byte("user-owned bytes\n")
		if err := os.WriteFile(targetPath, userBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		pkg := resolvedPlacePackageForPublishWithFiles(t, fixture, []targetprofile.PackageFile{
			{
				SourcePath: "payload/guide.md", DestinationPath: "mods/sample/guide.md",
				Mode: 0o644, Bytes: userBytes,
			},
			{
				SourcePath: "payload/second.md", DestinationPath: "mods/sample/second.md",
				Mode: 0o644, Bytes: []byte("second fixture file\n"),
			},
		})
		if result, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{pkg}); err == nil ||
			!strings.Contains(err.Error(), "mods/sample/guide.md") {
			t.Fatalf("CommitPlaceUpserts over identical user file = %#v, %v; want refusal naming mods/sample/guide.md", result, err)
		}
		got, err := os.ReadFile(targetPath)
		info, statErr := os.Stat(targetPath)
		if err != nil || statErr != nil || !bytes.Equal(got, userBytes) || info.Mode().Perm() != 0o644 {
			t.Fatalf("user file changed: bytes=%q stat=%v read=%v statErr=%v", got, info, err, statErr)
		}
		if _, err := os.Lstat(filepath.Join(fixture.root, "mods", "sample", "second.md")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("package sibling was published after collision: %v", err)
		}
		assertPlacePublishPathAbsent(t, filepath.Join(fixture.state, "ownership"))
		assertPlacePublishPathAbsent(t, filepath.Join(fixture.state, "packages"))
	})

	t.Run("pre-existing parent proof survives a no-op upsert", func(t *testing.T) {
		fixture := newPlaceAdmissionFixture(t)
		setPlacePublishEnvironment(t, fixture)
		if err := targetprofile.RecordApproval(fixture.binding); err != nil {
			t.Fatal(err)
		}
		parentPath := filepath.Join(fixture.root, "mods", "sample")
		if err := os.MkdirAll(parentPath, 0o755); err != nil {
			t.Fatal(err)
		}
		root, err := fsboundary.OpenDir(fixture.binding.CanonicalRoot)
		if err != nil {
			t.Fatal(err)
		}
		parent, err := root.OpenPath(filepath.Join("mods", "sample"))
		if err != nil {
			_ = root.Close()
			t.Fatal(err)
		}
		parentIdentity := parent.Identity()
		if err := parent.Close(); err != nil {
			_ = root.Close()
			t.Fatal(err)
		}
		if err := root.Close(); err != nil {
			t.Fatal(err)
		}

		pkg := resolvedPlacePackageForPublish(t, fixture)
		if result, err := CommitPlaceUpserts(
			context.Background(), fixture.binding, fixture.raw, fixture.env,
			[]marketplace.ResolvedPlacePackage{pkg},
		); err != nil || len(result.Changed) == 0 {
			t.Fatalf("initial upsert = %#v, %v", result, err)
		}
		owner, snapshot := openPlacePublishOwnership(t, fixture)
		projection, err := owner.PlaceFromSnapshot(snapshot)
		if err != nil || len(projection.Packages) != 1 || len(projection.Packages[0].Files) != 1 ||
			projection.Packages[0].Files[0].Parent == nil ||
			!projection.Packages[0].Files[0].Parent.SameObject(parentIdentity) {
			t.Fatalf("installed file parent proof = %#v, %v", projection, err)
		}
		stateBefore, err := os.ReadFile(owner.StateFile())
		if err != nil {
			t.Fatal(err)
		}
		stateInfoBefore, err := os.Stat(owner.StateFile())
		if err != nil {
			t.Fatal(err)
		}
		result, err := CommitPlaceUpserts(
			context.Background(), fixture.binding, fixture.raw, fixture.env,
			[]marketplace.ResolvedPlacePackage{pkg},
		)
		snapshot, snapshotErr := owner.SnapshotState()
		after, projectionErr := owner.PlaceFromSnapshot(snapshot)
		stateAfter, readErr := os.ReadFile(owner.StateFile())
		stateInfoAfter, statErr := os.Stat(owner.StateFile())
		if err != nil || snapshotErr != nil || projectionErr != nil || readErr != nil || statErr != nil ||
			len(result.Changed) != 0 || !bytes.Equal(stateBefore, stateAfter) ||
			!stateInfoBefore.ModTime().Equal(stateInfoAfter.ModTime()) ||
			after.Packages[0].Files[0].Parent == nil ||
			!after.Packages[0].Files[0].Parent.SameObject(parentIdentity) {
			t.Fatalf("no-op upsert changed or lost parent proof: result=%#v err=%v snapshot=%v projection=%v read=%v stat=%v",
				result, err, snapshotErr, projectionErr, readErr, statErr)
		}
	})

	t.Run("missing parent is marked for transaction creation", func(t *testing.T) {
		fixture := newPlaceAdmissionFixture(t)
		setPlacePublishEnvironment(t, fixture)
		if err := targetprofile.RecordApproval(fixture.binding); err != nil {
			t.Fatal(err)
		}
		pkg := resolvedPlacePackageForPublish(t, fixture)
		prepared, err := preparePlaceUpserts(
			context.Background(), fixture.binding, fixture.raw, fixture.env,
			[]marketplace.ResolvedPlacePackage{pkg},
		)
		if err != nil || !prepared.changed || len(prepared.plan.Writes) != 1 {
			t.Fatalf("prepared missing-parent upsert = %#v, %v", prepared, err)
		}
		write := prepared.plan.Writes[0]
		if write.Parent != nil || !write.ParentCreated {
			t.Fatalf("missing-parent write proof = parent %#v, parent-created %t", write.Parent, write.ParentCreated)
		}
	})

	t.Run("oversized package file is refused before generation", func(t *testing.T) {
		fixture := newPlaceAdmissionFixture(t)
		setPlacePublishEnvironment(t, fixture)
		if err := targetprofile.RecordApproval(fixture.binding); err != nil {
			t.Fatal(err)
		}
		pkg := resolvedPlacePackageForPublishWithFiles(t, fixture, []targetprofile.PackageFile{{
			SourcePath: "payload/guide.md", DestinationPath: "mods/sample/guide.md",
			Mode: 0o644, Bytes: bytes.Repeat([]byte("x"), int(dependencytxn.PlaceFileLimit)+1),
		}})
		if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{pkg}); err == nil ||
			!strings.Contains(err.Error(), "placement file limit") {
			t.Fatalf("oversized place package error = %v", err)
		}
		assertPlacePublishPathAbsent(t, filepath.Join(fixture.state, "packages"))
		assertPlacePublishPathAbsent(t, filepath.Join(fixture.state, "ownership"))
	})

	t.Run("approved upsert is stable and guards revalidation", func(t *testing.T) {
		fixture := newPlaceAdmissionFixture(t)
		setPlacePublishEnvironment(t, fixture)
		if err := targetprofile.RecordApproval(fixture.binding); err != nil {
			t.Fatal(err)
		}
		pkg := resolvedPlacePackageForPublish(t, fixture)
		result, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{pkg})
		if err != nil {
			t.Fatalf("CommitPlaceUpserts: %v", err)
		}
		targetPath := filepath.Join(fixture.root, "mods", "sample", "guide.md")
		assertPlacePublishFile(t, targetPath, pkg.Files[0].Bytes, pkg.Files[0].Mode)
		if len(result.Changed) == 0 {
			t.Fatalf("first commit changed no paths: %#v", result)
		}

		store, snapshot := openPlacePublishOwnership(t, fixture)
		projection, err := store.PlaceFromSnapshot(snapshot)
		if err != nil || len(projection.Packages) != 1 ||
			projection.Packages[0].Binding != pkg.Pin.LockHostPackageIdentity {
			t.Fatalf("stored place projection = %#v, %v", projection, err)
		}
		statePath := store.StateFile()
		stateBefore, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatal(err)
		}
		targetBefore, err := os.Stat(targetPath)
		if err != nil {
			t.Fatal(err)
		}
		stateBeforeInfo, err := os.Stat(statePath)
		if err != nil {
			t.Fatal(err)
		}
		if result, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{pkg}); err != nil || len(result.Changed) != 0 {
			t.Fatalf("repeat CommitPlaceUpserts = %#v, %v", result, err)
		}
		targetAfter, err := os.Stat(targetPath)
		stateAfter, readErr := os.ReadFile(statePath)
		stateAfterInfo, statErr := os.Stat(statePath)
		if err != nil || readErr != nil || statErr != nil ||
			!targetBefore.ModTime().Equal(targetAfter.ModTime()) ||
			!stateBeforeInfo.ModTime().Equal(stateAfterInfo.ModTime()) ||
			!bytes.Equal(stateBefore, stateAfter) {
			t.Fatalf("repeat upsert rewrote state/output: target=%v state=%v read=%v stat=%v", targetAfter, stateAfterInfo, readErr, statErr)
		}

		transactionState := filepath.Join(fixture.state, "dependencies")
		if err := os.MkdirAll(transactionState, 0o700); err != nil {
			t.Fatal(err)
		}
		pendingJournal := filepath.Join(transactionState, ".dependencytxn-pending.json")
		if err := os.WriteFile(pendingJournal, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{pkg}); !errors.Is(err, dependencytxn.ErrRecoveryRequired) {
			t.Fatalf("upsert with pending journal = %v, want ErrRecoveryRequired", err)
		}
		assertPlacePublishFile(t, targetPath, pkg.Files[0].Bytes, pkg.Files[0].Mode)
		if err := os.Remove(pendingJournal); err != nil {
			t.Fatal(err)
		}

		otherRoot := filepath.Join(fixture.env.Home, ".config", "other-invented-app")
		if err := os.MkdirAll(otherRoot, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("INVENTED_APP_HOME", otherRoot)
		if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{pkg}); err == nil ||
			!strings.Contains(err.Error(), "target.approval.root-mismatch") {
			t.Fatalf("changed override error = %v", err)
		}
		t.Setenv("INVENTED_APP_HOME", fixture.root)
		assertPlacePublishFile(t, targetPath, pkg.Files[0].Bytes, pkg.Files[0].Mode)
		if got, err := os.ReadFile(statePath); err != nil || !bytes.Equal(got, stateBefore) {
			t.Fatalf("override refusal changed ownership: %v", err)
		}

		changed := pkg
		changed.Files = append([]targetprofile.PackageFile(nil), pkg.Files...)
		changed.Files[0].Bytes = []byte("bytes no longer match the locked binding\n")
		if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{changed}); err == nil {
			t.Fatal("changed package bytes were accepted")
		}
		assertPlacePublishFile(t, targetPath, pkg.Files[0].Bytes, pkg.Files[0].Mode)
		if got, err := os.ReadFile(statePath); err != nil || !bytes.Equal(got, stateBefore) {
			t.Fatalf("package binding refusal changed ownership: %v", err)
		}
	})

	t.Run("same coordinate updates in place", func(t *testing.T) {
		fixture := newPlaceAdmissionFixture(t)
		setPlacePublishEnvironment(t, fixture)
		if err := targetprofile.RecordApproval(fixture.binding); err != nil {
			t.Fatal(err)
		}
		first := resolvedPlacePackageForPublish(t, fixture)
		if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{first}); err != nil {
			t.Fatalf("commit initial package: %v", err)
		}
		store, snapshot := openPlacePublishOwnership(t, fixture)
		projection, err := store.PlaceFromSnapshot(snapshot)
		if err != nil || len(projection.Packages) != 1 {
			t.Fatalf("initial place projection = %#v, %v", projection, err)
		}
		packageID := projection.Packages[0].ID

		unrelatedPath := filepath.Join(fixture.root, "user", "keep.txt")
		if err := os.MkdirAll(filepath.Dir(unrelatedPath), 0o755); err != nil {
			t.Fatal(err)
		}
		unrelatedBytes := []byte("unrelated user data\n")
		if err := os.WriteFile(unrelatedPath, unrelatedBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		updated := resolvedPlacePackageForPublishWithFiles(t, fixture, []targetprofile.PackageFile{{
			SourcePath: "payload/guide.md", DestinationPath: "mods/sample/guide.md",
			Mode: 0o644, Bytes: []byte("updated fixture package\n"),
		}})
		if updated.Entry.InstanceID != first.Entry.InstanceID || updated.Pin.RegistryID != first.Pin.RegistryID ||
			updated.Pin.Kind != first.Pin.Kind || updated.Pin.Name != first.Pin.Name {
			t.Fatal("updated fixture changed its package coordinate")
		}
		if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{updated}); err != nil {
			t.Fatalf("update package: %v", err)
		}
		assertPlacePublishFile(t, filepath.Join(fixture.root, "mods", "sample", "guide.md"), updated.Files[0].Bytes, updated.Files[0].Mode)
		assertPlacePublishFile(t, unrelatedPath, unrelatedBytes, 0o600)
		store, snapshot = openPlacePublishOwnership(t, fixture)
		projection, err = store.PlaceFromSnapshot(snapshot)
		if err != nil || len(projection.Packages) != 1 || projection.Packages[0].ID != packageID ||
			projection.Packages[0].Binding != updated.Pin.LockHostPackageIdentity {
			t.Fatalf("updated place projection = %#v, %v; want stable package ID %s and new binding", projection, err, packageID)
		}
	})

	t.Run("verification survives identical upsert and clears on new generation", func(t *testing.T) {
		fixture := newPlaceAdmissionFixture(t)
		setPlacePublishEnvironment(t, fixture)
		if err := targetprofile.RecordApproval(fixture.binding); err != nil {
			t.Fatal(err)
		}
		first := resolvedPlacePackageForPublish(t, fixture)
		if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{first}); err != nil {
			t.Fatalf("commit initial package: %v", err)
		}
		owner, snapshot := openPlacePublishOwnership(t, fixture)
		projection, err := owner.PlaceFromSnapshot(snapshot)
		if err != nil || len(projection.Packages) != 1 {
			t.Fatalf("initial projection = %#v, %v", projection, err)
		}
		verification := ownership.PlaceVerification{
			Binding: projection.Packages[0].Binding, GenerationKey: projection.Packages[0].GenerationKey,
			Check: fixture.identity.TargetID, Scope: "eager-package-load", HostVersionStatus: "unknown",
			Outcome: "pass", EvidenceSource: "initial-load",
		}
		desired, err := owner.PreparePlaceVerification(snapshot, projection.Packages[0].ID, verification)
		if err != nil {
			t.Fatal(err)
		}
		stateDir, err := dependencytxn.StateDir()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := dependencytxn.Commit(context.Background(), stateDir, []dependencytxn.DesiredFile{desired}); err != nil {
			t.Fatalf("persist place verification: %v", err)
		}
		stateBefore, err := os.ReadFile(owner.StateFile())
		if err != nil {
			t.Fatal(err)
		}
		stateInfo, err := os.Stat(owner.StateFile())
		if err != nil {
			t.Fatal(err)
		}
		targetPath := filepath.Join(fixture.root, "mods", "sample", "guide.md")
		targetInfo, err := os.Stat(targetPath)
		if err != nil {
			t.Fatal(err)
		}
		if result, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{first}); err != nil || len(result.Changed) != 0 {
			t.Fatalf("identical upsert after verification = %#v, %v", result, err)
		}
		currentSnapshot, err := owner.SnapshotState()
		if err != nil {
			t.Fatal(err)
		}
		verifiedProjection, err := owner.PlaceFromSnapshot(currentSnapshot)
		if err != nil || verifiedProjection.Packages[0].Verification == nil ||
			*verifiedProjection.Packages[0].Verification != verification {
			t.Fatalf("verified projection before no-op = %#v, %v", verifiedProjection, err)
		}
		stateAfter, err := os.ReadFile(owner.StateFile())
		stateAfterInfo, statErr := os.Stat(owner.StateFile())
		targetAfter, targetStatErr := os.Stat(targetPath)
		if err != nil || statErr != nil || targetStatErr != nil || !bytes.Equal(stateBefore, stateAfter) ||
			!stateInfo.ModTime().Equal(stateAfterInfo.ModTime()) || !targetInfo.ModTime().Equal(targetAfter.ModTime()) {
			t.Fatalf("identical upsert rewrote verification or package: read=%v stat=%v targetStat=%v", err, statErr, targetStatErr)
		}

		updated := resolvedPlacePackageForPublishWithFiles(t, fixture, []targetprofile.PackageFile{{
			SourcePath: "payload/guide.md", DestinationPath: "mods/sample/guide.md",
			Mode: 0o644, Bytes: []byte("new package generation\n"),
		}})
		if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{updated}); err != nil {
			t.Fatalf("commit updated package: %v", err)
		}
		updatedSnapshot, err := owner.SnapshotState()
		if err != nil {
			t.Fatal(err)
		}
		updatedProjection, err := owner.PlaceFromSnapshot(updatedSnapshot)
		if err != nil || len(updatedProjection.Packages) != 1 ||
			updatedProjection.Packages[0].Binding == projection.Packages[0].Binding ||
			updatedProjection.Packages[0].GenerationKey == projection.Packages[0].GenerationKey ||
			updatedProjection.Packages[0].Verification != nil {
			t.Fatalf("updated projection = %#v, %v; want changed binding and no verification", updatedProjection, err)
		}
		assertPlacePublishFile(t, targetPath, updated.Files[0].Bytes, updated.Files[0].Mode)
	})
}

func TestPreparePlaceRetirementInaccessibleParent(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can open a directory without read permission")
	}
	fixture := newPlaceAdmissionFixture(t)
	setPlacePublishEnvironment(t, fixture)
	if err := targetprofile.RecordApproval(fixture.binding); err != nil {
		t.Fatal(err)
	}
	pkg := resolvedPlacePackageForPublish(t, fixture)
	if _, err := CommitPlaceUpserts(t.Context(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{pkg}); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(fixture.root, "mods", "sample")
	if err := os.Chmod(parent, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(parent, 0o700); err != nil {
			t.Error(err)
		}
	})
	id := placeInstallationID(fixture.identity.TargetID, fixture.binding.CanonicalRoot, fixture.binding.CanonicalStateRoot)
	if _, err := PreparePlaceRetirement(t.Context(), id); !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), "mods/sample") {
		t.Fatalf("retirement error = %v, want permission failure for mods/sample", err)
	}
}

func TestPlanPlaceRetirement(t *testing.T) {
	t.Run("prunes only unchanged owned files and cedes edits or absence", func(t *testing.T) {
		fixture := newPlaceAdmissionFixture(t)
		setPlacePublishEnvironment(t, fixture)
		if err := targetprofile.RecordApproval(fixture.binding); err != nil {
			t.Fatal(err)
		}
		files := []targetprofile.PackageFile{
			{SourcePath: "payload/keep.md", DestinationPath: "mods/sample/keep.md", Mode: 0o644, Bytes: []byte("keep\n")},
			{SourcePath: "payload/edited.md", DestinationPath: "mods/sample/edited.md", Mode: 0o644, Bytes: []byte("owned\n")},
			{SourcePath: "payload/missing.md", DestinationPath: "mods/sample/missing.md", Mode: 0o644, Bytes: []byte("missing\n")},
		}
		pkg := resolvedPlacePackageForPublishWithFiles(t, fixture, files)
		if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{pkg}); err != nil {
			t.Fatal(err)
		}
		userPath := filepath.Join(fixture.root, "mods", "sample", "user.txt")
		userBytes := []byte("user-owned\n")
		if err := os.WriteFile(userPath, userBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		editedPath := filepath.Join(fixture.root, "mods", "sample", "edited.md")
		if err := os.WriteFile(editedPath, []byte("operator edit\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		missingPath := filepath.Join(fixture.root, "mods", "sample", "missing.md")
		if err := os.Remove(missingPath); err != nil {
			t.Fatal(err)
		}
		owner, snapshot := openPlacePublishOwnership(t, fixture)
		installed, err := owner.PlaceFromSnapshot(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		stateBefore, err := os.ReadFile(owner.StateFile())
		if err != nil {
			t.Fatal(err)
		}
		editedBefore, err := os.ReadFile(editedPath)
		if err != nil {
			t.Fatal(err)
		}
		keepPath := filepath.Join(fixture.root, "mods", "sample", "keep.md")
		keepBefore, err := os.ReadFile(keepPath)
		if err != nil {
			t.Fatal(err)
		}
		rootInfoBefore, err := os.Stat(fixture.root)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := planPlaceRetirement(context.Background(), nil, installed, fixture.identity.TargetID); err == nil {
			t.Fatal("nil root was accepted")
		}

		root, err := fsboundary.OpenDir(fixture.binding.CanonicalRoot)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := planPlaceRetirement(context.Background(), root, installed, "not a target"); err == nil {
			t.Fatal("invalid target ID was accepted")
		}
		if _, err := planPlaceRetirement(context.Background(),
			root, ownership.PlaceProjection{Directories: installed.Directories}, fixture.identity.TargetID,
		); err == nil || !strings.Contains(err.Error(), "target.place.not-installed") {
			t.Fatalf("empty target projection error = %v", err)
		}
		survivor := installed.Packages[0]
		survivor.ID = strings.Repeat("0", 64)
		survivor.Kind = "other-app/mod"
		survivor.Name = "dependent"
		survivor.Binding.ProfileIdentity.TargetID = "other-app"
		survivor.Files = nil
		survivor.Requires = []string{installed.Packages[0].ID}
		withDependent := ownership.PlaceProjection{
			Packages:    append(append([]ownership.PlacePackage(nil), installed.Packages...), survivor),
			Directories: append([]dependencytxn.PlaceDirectory(nil), installed.Directories...),
		}
		if _, err := planPlaceRetirement(context.Background(), root, withDependent, fixture.identity.TargetID); err == nil ||
			!strings.Contains(err.Error(), "target.place.retirement-dependency") {
			t.Fatalf("surviving dependent error = %v", err)
		}
		planned, planErr := planPlaceRetirement(context.Background(), root, installed, fixture.identity.TargetID)
		closeErr := root.Close()
		if planErr != nil || closeErr != nil {
			t.Fatalf("planPlaceRetirement() = %#v, %v (close %v)", planned, planErr, closeErr)
		}
		var keepDigest string
		for _, file := range installed.Packages[0].Files {
			if file.Path == "mods/sample/keep.md" {
				keepDigest = strings.TrimPrefix(file.Digest, "sha256:")
			}
		}
		if len(planned.Prunes) != 1 || planned.Prunes[0].Path != "mods/sample/keep.md" ||
			!planned.Prunes[0].Expected.Exists || planned.Prunes[0].Expected.Digest != keepDigest ||
			planned.Prunes[0].Mode.Perm() != 0o644 {
			t.Fatalf("retirement prunes = %#v", planned.Prunes)
		}
		var recordedParent fsboundary.Identity
		for _, directory := range installed.Directories {
			if directory.Path == "mods/sample" {
				recordedParent = directory.Identity
			}
		}
		if !planned.Prunes[0].Parent.SameObject(recordedParent) || recordedParent.Inode == 0 {
			t.Fatalf("prune parent = %#v, recorded = %#v", planned.Prunes[0].Parent, recordedParent)
		}
		if !slices.Equal(planned.Ceded, []string{"mods/sample/edited.md", "mods/sample/missing.md"}) ||
			len(planned.Unproven) != 0 {
			t.Fatalf("ceded=%v unproven=%v", planned.Ceded, planned.Unproven)
		}
		if len(planned.Projection.Packages) != 0 ||
			!slices.Equal(planned.Projection.Directories, installed.Directories) {
			t.Fatalf("next projection = %#v; want packages removed and directories retained", planned.Projection)
		}
		for _, list := range [][]string{planned.Ceded, planned.Unproven} {
			if slices.Contains(list, "mods/sample/user.txt") {
				t.Fatalf("unowned file was classified: %v", list)
			}
		}
		stateAfter, stateErr := os.ReadFile(owner.StateFile())
		keepAfter, keepErr := os.ReadFile(keepPath)
		editedAfter, editedErr := os.ReadFile(editedPath)
		userAfter, userErr := os.ReadFile(userPath)
		if stateErr != nil || keepErr != nil || editedErr != nil || userErr != nil ||
			!bytes.Equal(stateBefore, stateAfter) || !bytes.Equal(keepBefore, keepAfter) ||
			!bytes.Equal(editedBefore, editedAfter) || !bytes.Equal(userBytes, userAfter) {
			t.Fatalf("planning mutated state or files: state=%v keep=%v edited=%v user=%v",
				stateErr, keepErr, editedErr, userErr)
		}
		if _, err := os.Stat(missingPath); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("planning restored missing file: %v", err)
		}
		rootInfoAfter, err := os.Stat(fixture.root)
		if err != nil || !os.SameFile(rootInfoBefore, rootInfoAfter) {
			t.Fatalf("planning changed target root identity: before=%v after=%v err=%v", rootInfoBefore, rootInfoAfter, err)
		}
	})

	t.Run("same bytes under a replaced parent are unproven", func(t *testing.T) {
		fixture := newPlaceAdmissionFixture(t)
		setPlacePublishEnvironment(t, fixture)
		if err := targetprofile.RecordApproval(fixture.binding); err != nil {
			t.Fatal(err)
		}
		pkg := resolvedPlacePackageForPublish(t, fixture)
		if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{pkg}); err != nil {
			t.Fatal(err)
		}
		owner, snapshot := openPlacePublishOwnership(t, fixture)
		installed, err := owner.PlaceFromSnapshot(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		stateBefore, err := os.ReadFile(owner.StateFile())
		if err != nil {
			t.Fatal(err)
		}
		parent := filepath.Join(fixture.root, "mods", "sample")
		oldParent := parent + ".old"
		if err := os.Rename(parent, oldParent); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(parent, 0o755); err != nil {
			t.Fatal(err)
		}
		file := pkg.Files[0]
		if err := os.WriteFile(filepath.Join(parent, "guide.md"), file.Bytes, file.Mode); err != nil {
			t.Fatal(err)
		}
		root, err := fsboundary.OpenDir(fixture.binding.CanonicalRoot)
		if err != nil {
			t.Fatal(err)
		}
		planned, planErr := planPlaceRetirement(context.Background(), root, installed, fixture.identity.TargetID)
		closeErr := root.Close()
		if planErr != nil || closeErr != nil {
			t.Fatalf("planPlaceRetirement() = %#v, %v (close %v)", planned, planErr, closeErr)
		}
		if len(planned.Prunes) != 0 ||
			!slices.Equal(planned.Unproven, []string{"mods/sample/guide.md"}) {
			t.Fatalf("replacement-parent plan = prunes %v, unproven %v", planned.Prunes, planned.Unproven)
		}
		got, readErr := os.ReadFile(filepath.Join(parent, "guide.md"))
		stateAfter, stateErr := os.ReadFile(owner.StateFile())
		if readErr != nil || stateErr != nil || !bytes.Equal(got, file.Bytes) || !bytes.Equal(stateBefore, stateAfter) {
			t.Fatalf("replacement-parent planning changed data: read=%v state=%v", readErr, stateErr)
		}
	})

	t.Run("same bytes under a replaced pre-existing parent are unproven", func(t *testing.T) {
		fixture := newPlaceAdmissionFixture(t)
		setPlacePublishEnvironment(t, fixture)
		if err := targetprofile.RecordApproval(fixture.binding); err != nil {
			t.Fatal(err)
		}
		parent := filepath.Join(fixture.root, "mods", "sample")
		if err := os.MkdirAll(parent, 0o755); err != nil {
			t.Fatal(err)
		}
		pkg := resolvedPlacePackageForPublish(t, fixture)
		if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{pkg}); err != nil {
			t.Fatal(err)
		}
		owner, snapshot := openPlacePublishOwnership(t, fixture)
		installed, err := owner.PlaceFromSnapshot(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if installed.Packages[0].Files[0].Parent == nil {
			t.Fatal("pre-existing directory install did not persist parent proof")
		}
		stateBefore, err := os.ReadFile(owner.StateFile())
		if err != nil {
			t.Fatal(err)
		}
		oldParent := parent + ".old"
		if err := os.Rename(parent, oldParent); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(parent, 0o755); err != nil {
			t.Fatal(err)
		}
		file := pkg.Files[0]
		if err := os.WriteFile(filepath.Join(parent, "guide.md"), file.Bytes, file.Mode); err != nil {
			t.Fatal(err)
		}
		root, err := fsboundary.OpenDir(fixture.binding.CanonicalRoot)
		if err != nil {
			t.Fatal(err)
		}
		planned, planErr := planPlaceRetirement(context.Background(), root, installed, fixture.identity.TargetID)
		closeErr := root.Close()
		if planErr != nil || closeErr != nil {
			t.Fatalf("planPlaceRetirement() = %#v, %v (close %v)", planned, planErr, closeErr)
		}
		if len(planned.Prunes) != 0 ||
			!slices.Equal(planned.Unproven, []string{"mods/sample/guide.md"}) {
			t.Fatalf("replacement pre-existing parent plan = prunes %v, unproven %v", planned.Prunes, planned.Unproven)
		}
		got, readErr := os.ReadFile(filepath.Join(parent, "guide.md"))
		stateAfter, stateErr := os.ReadFile(owner.StateFile())
		if readErr != nil || stateErr != nil || !bytes.Equal(got, file.Bytes) || !bytes.Equal(stateBefore, stateAfter) {
			t.Fatalf("replacement pre-existing parent planning changed data: read=%v state=%v", readErr, stateErr)
		}
	})

	t.Run("pre-existing parent proof enables retirement and legacy files remain unproven", func(t *testing.T) {
		fixture := newPlaceAdmissionFixture(t)
		setPlacePublishEnvironment(t, fixture)
		if err := targetprofile.RecordApproval(fixture.binding); err != nil {
			t.Fatal(err)
		}
		parent := filepath.Join(fixture.root, "mods", "sample")
		if err := os.MkdirAll(parent, 0o755); err != nil {
			t.Fatal(err)
		}
		pkg := resolvedPlacePackageForPublish(t, fixture)
		if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, []marketplace.ResolvedPlacePackage{pkg}); err != nil {
			t.Fatal(err)
		}
		owner, snapshot := openPlacePublishOwnership(t, fixture)
		installed, err := owner.PlaceFromSnapshot(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if len(installed.Packages) != 1 || len(installed.Packages[0].Files) != 1 ||
			installed.Packages[0].Files[0].Parent == nil {
			t.Fatalf("pre-existing parent proof was not persisted: %#v", installed)
		}
		root, err := fsboundary.OpenDir(fixture.binding.CanonicalRoot)
		if err != nil {
			t.Fatal(err)
		}
		planned, planErr := planPlaceRetirement(context.Background(), root, installed, fixture.identity.TargetID)
		legacy := installed
		legacy.Packages = append([]ownership.PlacePackage(nil), installed.Packages...)
		legacy.Packages[0].Files = append([]ownership.PlaceFile(nil), installed.Packages[0].Files...)
		legacy.Packages[0].Files[0].Parent = nil
		legacyPlanned, legacyErr := planPlaceRetirement(context.Background(), root, legacy, fixture.identity.TargetID)
		closeErr := root.Close()
		if planErr != nil || legacyErr != nil || closeErr != nil {
			t.Fatalf("planPlaceRetirement() = %#v, %v; legacy=%#v, %v (close %v)",
				planned, planErr, legacyPlanned, legacyErr, closeErr)
		}
		if len(planned.Prunes) != 1 || len(planned.Unproven) != 0 ||
			!slices.Equal(planned.Prunes, []dependencytxn.PlacePrune{{
				Path: "mods/sample/guide.md", Parent: *installed.Packages[0].Files[0].Parent,
				Expected: dependencytxn.Generation{
					Exists: true, Digest: strings.TrimPrefix(installed.Packages[0].Files[0].Digest, "sha256:"),
				},
				Mode: installed.Packages[0].Files[0].Mode,
			}}) {
			t.Fatalf("recorded pre-existing parent plan = prunes %v, unproven %v", planned.Prunes, planned.Unproven)
		}
		if len(legacyPlanned.Prunes) != 0 ||
			!slices.Equal(legacyPlanned.Unproven, []string{"mods/sample/guide.md"}) {
			t.Fatalf("legacy file plan = prunes %v, unproven %v", legacyPlanned.Prunes, legacyPlanned.Unproven)
		}
	})
}

func TestPlanPlaceDeselection(t *testing.T) {
	fixture := newPlaceAdmissionFixture(t)
	setPlacePublishEnvironment(t, fixture)
	if err := targetprofile.RecordApproval(fixture.binding); err != nil {
		t.Fatal(err)
	}
	retiringFiles := []targetprofile.PackageFile{
		{SourcePath: "payload/remove.md", DestinationPath: "mods/sample/remove.md", Mode: 0o644, Bytes: []byte("remove\n")},
		{SourcePath: "payload/edit.md", DestinationPath: "mods/sample/edit.md", Mode: 0o644, Bytes: []byte("owned\n")},
		{SourcePath: "payload/missing.md", DestinationPath: "mods/sample/missing.md", Mode: 0o644, Bytes: []byte("missing\n")},
	}
	retiring := resolvedPlacePackageForPublishWithFiles(t, fixture, retiringFiles)
	selected := resolvedPlacePackageNamedForPublish(t, fixture, "selected", []targetprofile.PackageFile{{
		SourcePath: "payload/selected.md", DestinationPath: "mods/selected/selected.md",
		Mode: 0o644, Bytes: []byte("selected\n"),
	}})
	if _, err := CommitPlaceUpserts(
		context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{retiring, selected},
	); err != nil {
		t.Fatal(err)
	}
	editedPath := filepath.Join(fixture.root, "mods", "sample", "edit.md")
	editedBytes := []byte("edited by user\n")
	if err := os.WriteFile(editedPath, editedBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	missingPath := filepath.Join(fixture.root, "mods", "sample", "missing.md")
	if err := os.Remove(missingPath); err != nil {
		t.Fatal(err)
	}
	selectedPath := filepath.Join(fixture.root, "mods", "selected", "selected.md")
	selectedBytes := []byte("selected drift\n")
	if err := os.WriteFile(selectedPath, selectedBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	owner, snapshot := openPlacePublishOwnership(t, fixture)
	installed, err := owner.PlaceFromSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var selectedID string
	for _, pkg := range installed.Packages {
		if pkg.Name == "selected" {
			selectedID = pkg.ID
		}
	}
	if selectedID == "" {
		t.Fatal("selected package was not installed")
	}
	sameTargetOtherRevision := installed.Packages[0]
	sameTargetOtherRevision.ID = strings.Repeat("f", 64)
	sameTargetOtherRevision.Name = "other-revision"
	sameTargetOtherRevision.Binding.ProfileIdentity.RevisionDigest = "sha256:" + strings.Repeat("1", 64)
	sameTargetOtherRevision.Files = nil
	sameTargetOtherRevision.Requires = nil
	sameTargetOtherRevision.Verification = nil
	otherTarget := sameTargetOtherRevision
	otherTarget.ID = strings.Repeat("e", 64)
	otherTarget.Name = "other-target"
	otherTarget.Kind = "other-app/mod"
	otherTarget.Binding.ProfileIdentity = targetprofile.Identity{
		TargetID: "other-app", SourceID: fixture.identity.SourceID,
		RevisionDigest: "sha256:" + strings.Repeat("2", 64),
	}
	installed.Packages = append(installed.Packages, sameTargetOtherRevision, otherTarget)

	root, err := fsboundary.OpenDir(fixture.root)
	if err != nil {
		t.Fatal(err)
	}
	planned, planErr := planPlaceDeselection(
		context.Background(), root, installed, fixture.identity, map[string]struct{}{selectedID: {}},
	)
	if closeErr := root.Close(); planErr != nil || closeErr != nil {
		t.Fatalf("planPlaceDeselection() = %#v, %v (close %v)", planned, planErr, closeErr)
	}
	if len(planned.Prunes) != 1 || planned.Prunes[0].Path != "mods/sample/remove.md" ||
		!slices.Equal(planned.Ceded, []string{"mods/sample/edit.md", "mods/sample/missing.md"}) ||
		len(planned.Unproven) != 0 {
		t.Fatalf("deselection plan prunes=%v ceded=%v unproven=%v", planned.Prunes, planned.Ceded, planned.Unproven)
	}
	for _, path := range append(append([]string(nil), planned.Ceded...), planned.Unproven...) {
		if path == "mods/selected/selected.md" {
			t.Fatalf("selected drift was classified for removal: %#v", planned)
		}
	}
	for _, pkg := range planned.Projection.Packages {
		if pkg.ID == selectedID || pkg.ID == sameTargetOtherRevision.ID || pkg.ID == otherTarget.ID {
			continue
		}
		t.Fatalf("unexpected package retained after deselection: %#v", pkg)
	}
	if len(planned.Projection.Packages) != 3 {
		t.Fatalf("deselection projection packages = %#v", planned.Projection.Packages)
	}
	allSelected := make(map[string]struct{})
	for _, pkg := range installed.Packages {
		if pkg.Binding.ProfileIdentity == fixture.identity {
			allSelected[pkg.ID] = struct{}{}
		}
	}
	noOpRoot, err := fsboundary.OpenDir(fixture.root)
	if err != nil {
		t.Fatal(err)
	}
	noOp, noOpErr := planPlaceDeselection(context.Background(), noOpRoot, installed, fixture.identity, allSelected)
	noOpCloseErr := noOpRoot.Close()
	if noOpErr != nil || noOpCloseErr != nil || len(noOp.Prunes) != 0 ||
		len(noOp.Ceded) != 0 || len(noOp.Unproven) != 0 ||
		len(noOp.Projection.Packages) != len(installed.Packages) {
		t.Fatalf("all-selected no-op plan = %#v, %v (close %v)", noOp, noOpErr, noOpCloseErr)
	}
	detached := false
	for i := range noOp.Projection.Packages {
		if len(noOp.Projection.Packages[i].Files) == 0 {
			continue
		}
		before := installed.Packages[i].Files[0].Path
		noOp.Projection.Packages[i].Files[0].Path = "detached-check.txt"
		detached = installed.Packages[i].Files[0].Path == before
		break
	}
	if !detached {
		t.Fatal("empty-removal projection was not detached from installed state")
	}
	if got, err := os.ReadFile(editedPath); err != nil || !bytes.Equal(got, editedBytes) {
		t.Fatalf("deselection planning changed edited file: %q, %v", got, err)
	}
	if got, err := os.ReadFile(selectedPath); err != nil || !bytes.Equal(got, selectedBytes) {
		t.Fatalf("deselection planning changed selected drift: %q, %v", got, err)
	}

	emptyRoot, err := fsboundary.OpenDir(fixture.root)
	if err != nil {
		t.Fatal(err)
	}
	allRemoved, allErr := planPlaceDeselection(context.Background(), emptyRoot, installed, fixture.identity, nil)
	closeErr := emptyRoot.Close()
	if allErr != nil || closeErr != nil {
		t.Fatalf("empty-selection plan = %#v, %v (close %v)", allRemoved, allErr, closeErr)
	}
	if len(allRemoved.Prunes) != 1 || len(allRemoved.Projection.Packages) != 2 {
		t.Fatalf("explicit empty selection did not remove only exact profile: %#v", allRemoved)
	}
	remaining := make(map[string]struct{})
	for _, pkg := range allRemoved.Projection.Packages {
		if pkg.Binding.ProfileIdentity == fixture.identity {
			t.Fatalf("empty selection retained a package for its explicit profile: %#v", pkg)
		}
		remaining[pkg.ID] = struct{}{}
	}
	if _, ok := remaining[sameTargetOtherRevision.ID]; !ok {
		t.Fatal("empty selection removed a different profile revision")
	}
	if _, ok := remaining[otherTarget.ID]; !ok {
		t.Fatal("empty selection removed another target's package")
	}
	emptyMapRoot, err := fsboundary.OpenDir(fixture.root)
	if err != nil {
		t.Fatal(err)
	}
	emptySelection, emptySelectionErr := planPlaceDeselection(
		context.Background(), emptyMapRoot, installed, fixture.identity, map[string]struct{}{},
	)
	emptyCloseErr := emptyMapRoot.Close()
	if emptySelectionErr != nil || emptyCloseErr != nil ||
		len(emptySelection.Prunes) != len(allRemoved.Prunes) ||
		len(emptySelection.Projection.Packages) != len(allRemoved.Projection.Packages) {
		t.Fatalf("empty-map selection = %#v, %v (close %v)", emptySelection, emptySelectionErr, emptyCloseErr)
	}
	invalidRoot, err := fsboundary.OpenDir(fixture.root)
	if err != nil {
		t.Fatal(err)
	}
	invalidProfile := targetprofile.Identity{}
	if _, err := planPlaceDeselection(context.Background(), invalidRoot, installed, invalidProfile, nil); err == nil {
		_ = invalidRoot.Close()
		t.Fatal("empty profile identity was accepted")
	}
	if err := invalidRoot.Close(); err != nil {
		t.Fatal(err)
	}

	retiringID := placePackageID(retiring.Entry.URL, retiring.Revision.Coordinate)
	withDependent := installed
	withDependent.Packages = slices.Clone(installed.Packages)
	for i, pkg := range withDependent.Packages {
		if pkg.ID == sameTargetOtherRevision.ID {
			withDependent.Packages[i].Requires = []string{retiringID}
			break
		}
	}
	dependentRoot, err := fsboundary.OpenDir(fixture.root)
	if err != nil {
		t.Fatal(err)
	}
	_, dependencyErr := planPlaceDeselection(
		context.Background(), dependentRoot, withDependent, fixture.identity, map[string]struct{}{selectedID: {}},
	)
	_ = dependentRoot.Close()
	if dependencyErr == nil || !strings.Contains(dependencyErr.Error(), "target.place.retirement-dependency") {
		t.Fatalf("surviving dependant error = %v", dependencyErr)
	}

	unproven := installed
	unproven.Directories = nil
	unproven.Packages = append([]ownership.PlacePackage(nil), installed.Packages...)
	for i := range unproven.Packages {
		for j := range unproven.Packages[i].Files {
			unproven.Packages[i].Files[j].Parent = nil
		}
	}
	unprovenRoot, err := fsboundary.OpenDir(fixture.root)
	if err != nil {
		t.Fatal(err)
	}
	unprovenPlan, unprovenErr := planPlaceDeselection(
		context.Background(), unprovenRoot, unproven, fixture.identity, map[string]struct{}{selectedID: {}},
	)
	_ = unprovenRoot.Close()
	if unprovenErr != nil || len(unprovenPlan.Prunes) != 0 || len(unprovenPlan.Unproven) != len(retiringFiles) {
		t.Fatalf("unproven deselection plan = %#v, %v", unprovenPlan, unprovenErr)
	}
}

// spec: target-profile-place/edited-file-keeps-the-whole-package-and-blocks-upgrade
// spec: target-profile-place/deleted-file-is-treated-as-an-edit
func TestCommitPlaceRefusesEditedUpgradeAndDeletedFile(t *testing.T) {
	for _, test := range []struct {
		name    string
		deleted bool
	}{
		{name: "edited upgrade"},
		{name: "deleted without upgrade", deleted: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newPlaceAdmissionFixture(t)
			setPlacePublishEnvironment(t, fixture)
			if err := targetprofile.RecordApproval(fixture.binding); err != nil {
				t.Fatal(err)
			}
			originalFiles := []targetprofile.PackageFile{
				{
					SourcePath: "payload/guide.md", DestinationPath: "mods/sample/guide.md",
					Mode: 0o644, Bytes: []byte("original guide\n"),
				},
				{
					SourcePath: "payload/second.md", DestinationPath: "mods/sample/second.md",
					Mode: 0o644, Bytes: []byte("original second\n"),
				},
			}
			original := resolvedPlacePackageForPublishWithFiles(t, fixture, originalFiles)
			if _, err := CommitPlaceUpserts(
				context.Background(), fixture.binding, fixture.raw, fixture.env,
				[]marketplace.ResolvedPlacePackage{original},
			); err != nil {
				t.Fatalf("install original package: %v", err)
			}
			owner, _ := openPlacePublishOwnership(t, fixture)
			stateBefore, err := os.ReadFile(owner.StateFile())
			if err != nil {
				t.Fatal(err)
			}

			guidePath := filepath.Join(fixture.root, "mods", "sample", "guide.md")
			secondPath := filepath.Join(fixture.root, "mods", "sample", "second.md")
			newPath := filepath.Join(fixture.root, "mods", "sample", "new.md")
			expectedReason := "owned file drifted"
			var candidate marketplace.ResolvedPlacePackage
			var editedBytes []byte
			if test.deleted {
				expectedReason = "owned file is missing"
				if err := os.Remove(guidePath); err != nil {
					t.Fatal(err)
				}
				candidate = original
			} else {
				editedBytes = []byte("edited by user\n")
				if err := os.WriteFile(guidePath, editedBytes, 0o644); err != nil {
					t.Fatal(err)
				}
				candidateFiles := slices.Clone(original.Files)
				candidateFiles[0].Bytes = []byte("upgraded guide\n")
				candidateFiles[1].Bytes = []byte("upgraded second\n")
				candidateFiles = append(candidateFiles, targetprofile.PackageFile{
					SourcePath: "payload/new.md", DestinationPath: "mods/sample/new.md",
					Mode: 0o644, Bytes: []byte("new sibling\n"),
				})
				candidate = resolvedPlacePackageForPublishWithFiles(t, fixture, candidateFiles)
			}

			result, err := CommitPlaceUpserts(
				context.Background(), fixture.binding, fixture.raw, fixture.env,
				[]marketplace.ResolvedPlacePackage{candidate},
			)
			if err == nil || !strings.Contains(err.Error(), "mods/sample/guide.md") ||
				!strings.Contains(err.Error(), expectedReason) || len(result.Changed) != 0 {
				t.Fatalf("CommitPlaceUpserts after %s = %#v, %v", test.name, result, err)
			}
			if test.deleted {
				if _, err := os.Lstat(guidePath); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("deleted guide was recreated: %v", err)
				}
			} else {
				assertPlacePublishFile(t, guidePath, editedBytes, 0o644)
			}
			assertPlacePublishFile(t, secondPath, original.Files[1].Bytes, 0o644)
			if _, err := os.Lstat(newPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("refused package published its new sibling: %v", err)
			}
			if stateAfter, err := os.ReadFile(owner.StateFile()); err != nil || !bytes.Equal(stateAfter, stateBefore) {
				t.Fatalf("refused package changed ownership state: %v", err)
			}
		})
	}
}

// spec: target-profile-place/an-installed-package-keeps-its-projection-on-conflict
func TestCommitPlaceKeepsInstalledPackageOnConflict(t *testing.T) {
	fixture, retiring, selected := installPlaceDeselectionPackages(t)
	owner, _ := openPlacePublishOwnership(t, fixture)
	stateBefore, err := os.ReadFile(owner.StateFile())
	if err != nil {
		t.Fatal(err)
	}
	updatedSample := resolvedPlacePackageNamedForPublish(t, fixture, "sample", []targetprofile.PackageFile{
		{
			SourcePath: "payload/edit.md", DestinationPath: "mods/sample/edit.md",
			Mode: 0o644, Bytes: []byte("updated edit\n"),
		},
		{
			SourcePath: "payload/new.md", DestinationPath: "mods/sample/new.md",
			Mode: 0o644, Bytes: []byte("new sibling\n"),
		},
		{
			SourcePath: "payload/selected.md", DestinationPath: "mods/selected/selected.md",
			Mode: 0o644, Bytes: []byte("conflicting selected path\n"),
		},
	})
	result, err := CommitPlaceUpserts(
		context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{updatedSample, selected},
	)
	if err == nil || !strings.Contains(err.Error(), "mods/selected/selected.md") || len(result.Changed) != 0 {
		t.Fatalf("conflicting package commit = %#v, %v", result, err)
	}
	for _, pkg := range []marketplace.ResolvedPlacePackage{retiring, selected} {
		for _, file := range pkg.Files {
			assertPlacePublishFile(t, filepath.Join(fixture.root, filepath.FromSlash(file.DestinationPath)), file.Bytes, file.Mode)
		}
	}
	if _, err := os.Lstat(filepath.Join(fixture.root, "mods", "sample", "new.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("conflicting package published its new sibling: %v", err)
	}
	if stateAfter, err := os.ReadFile(owner.StateFile()); err != nil || !bytes.Equal(stateAfter, stateBefore) {
		t.Fatalf("conflicting package changed ownership state: %v", err)
	}
}

// spec: target-profile-place/deselection-retires-owned-files-and-cedes-edits
// spec: target-profile-place/created-directories-are-removed-only-when-empty-and-identical
func TestCommitPlaceDeselectionPrunesOnlyEmptyRecordedDirectories(t *testing.T) {
	for _, test := range []struct {
		name     string
		ceded    bool
		replaced bool
	}{
		{name: "empty"},
		{name: "ceded edit", ceded: true},
		{name: "replaced directory", replaced: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture, retiring, selected := installPlaceDeselectionPackages(t)
			owner, snapshot := openPlacePublishOwnership(t, fixture)
			projection, err := owner.PlaceFromSnapshot(snapshot)
			if err != nil {
				t.Fatal(err)
			}
			var recordedSampleDir dependencytxn.PlaceDirectory
			for _, directory := range projection.Directories {
				if directory.Path == "mods/sample" {
					recordedSampleDir = directory
					break
				}
			}
			if recordedSampleDir.Path == "" {
				t.Fatalf("installed ownership has no recorded mods/sample directory: %#v", projection.Directories)
			}
			sampleDir := filepath.Join(fixture.root, "mods", "sample")
			sampleDirIdentity := func(path string) fsboundary.Identity {
				t.Helper()
				directory, err := fsboundary.OpenDir(path)
				if err != nil {
					t.Fatal(err)
				}
				identity := directory.Identity()
				if err := directory.Close(); err != nil {
					t.Fatal(err)
				}
				return identity
			}
			if identity := sampleDirIdentity(sampleDir); !identity.SameObject(recordedSampleDir.Identity) {
				t.Fatalf("installed mods/sample identity = %+v, want recorded %+v", identity, recordedSampleDir.Identity)
			}
			statePath := owner.StateFile()
			stateBefore, err := os.ReadFile(statePath)
			if err != nil {
				t.Fatal(err)
			}
			editedBytes := []byte("edited by user\n")
			if test.ceded {
				if err := os.WriteFile(filepath.Join(sampleDir, "edit.md"), editedBytes, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			backupDir := filepath.Join(fixture.root, "mods", "sample-old")
			if test.replaced {
				if err := os.Rename(sampleDir, backupDir); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(sampleDir, 0o755); err != nil {
					t.Fatal(err)
				}
				for _, file := range retiring.Files {
					if err := os.WriteFile(
						filepath.Join(sampleDir, filepath.Base(filepath.FromSlash(file.DestinationPath))),
						file.Bytes, file.Mode,
					); err != nil {
						t.Fatal(err)
					}
				}
				if replacementIdentity := sampleDirIdentity(sampleDir); replacementIdentity.SameObject(recordedSampleDir.Identity) {
					t.Fatal("replacement mods/sample reused the recorded directory identity")
				}
			}

			result, ceded, err := commitPlaceChanges(
				context.Background(), fixture.binding, fixture.raw, fixture.env,
				[]marketplace.ResolvedPlacePackage{selected}, true, false,
			)
			if test.replaced {
				if err == nil || !strings.Contains(err.Error(), "target.place.retirement-unproven") {
					t.Fatalf("deselection with replaced directory = %#v, %v; want unproven parent refusal", result, err)
				}
				for _, file := range retiring.Files {
					name := filepath.Base(filepath.FromSlash(file.DestinationPath))
					assertPlacePublishFile(t, filepath.Join(backupDir, name), file.Bytes, file.Mode)
					assertPlacePublishFile(t, filepath.Join(sampleDir, name), file.Bytes, file.Mode)
				}
				if identity := sampleDirIdentity(sampleDir); identity.SameObject(recordedSampleDir.Identity) {
					t.Fatal("refused replacement directory changed identity")
				}
				if got, err := os.ReadFile(statePath); err != nil || !bytes.Equal(got, stateBefore) {
					t.Fatalf("unproven retirement changed ownership: %v", err)
				}
				assertPlacePublishFile(
					t, filepath.Join(fixture.root, filepath.FromSlash(selected.Files[0].DestinationPath)),
					selected.Files[0].Bytes, selected.Files[0].Mode,
				)
				return
			}
			if err != nil {
				t.Fatalf("commit deselection: %v", err)
			}
			if test.ceded {
				if !slices.Equal(ceded, []string{"mods/sample/edit.md"}) {
					t.Fatalf("ceded paths = %v, want edited sample path", ceded)
				}
				if identity := sampleDirIdentity(sampleDir); !identity.SameObject(recordedSampleDir.Identity) {
					t.Fatalf("ceded directory identity = %+v, want original %+v", identity, recordedSampleDir.Identity)
				}
				assertPlacePublishFile(t, filepath.Join(sampleDir, "edit.md"), editedBytes, 0o644)
				if !slices.Contains(result.Retained, "mods/sample") {
					t.Fatalf("nonempty recorded directory was not retained: %#v", result)
				}
			} else {
				if _, err := os.Lstat(sampleDir); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("empty retiring directory remains: %v", err)
				}
				if len(ceded) != 0 {
					t.Fatalf("empty-directory deselection ceded paths: %v", ceded)
				}
				directoryPrune := slices.Index(result.Changed, "mods/sample")
				if directoryPrune < 0 {
					t.Fatalf("empty directory absent from changed paths: %v", result.Changed)
				}
				for _, file := range retiring.Files {
					filePrune := slices.Index(result.Changed, file.DestinationPath)
					if filePrune < 0 || filePrune >= directoryPrune {
						t.Fatalf("file prune %s did not precede directory prune: %v", file.DestinationPath, result.Changed)
					}
				}
			}
			assertPlacePublishFile(
				t, filepath.Join(fixture.root, filepath.FromSlash(selected.Files[0].DestinationPath)),
				selected.Files[0].Bytes, selected.Files[0].Mode,
			)
			afterSnapshot, err := owner.SnapshotState()
			if err != nil {
				t.Fatal(err)
			}
			afterProjection, err := owner.PlaceFromSnapshot(afterSnapshot)
			if err != nil || len(afterProjection.Packages) != 1 || afterProjection.Packages[0].Name != selected.Pin.Name {
				t.Fatalf("post-deselection ownership = %#v, %v", afterProjection, err)
			}
			if test.ceded {
				if identity := sampleDirIdentity(sampleDir); !identity.SameObject(recordedSampleDir.Identity) {
					t.Fatalf("ownership-retained directory identity changed: %+v", identity)
				}
			} else {
				retainedRecord := false
				for _, directory := range afterProjection.Directories {
					if directory.Path == recordedSampleDir.Path &&
						directory.Identity.SameObject(recordedSampleDir.Identity) {
						retainedRecord = true
						break
					}
				}
				if !retainedRecord {
					t.Fatalf("ownership discarded historical directory record: %#v", afterProjection.Directories)
				}
				stateBeforeRepeat, err := os.ReadFile(statePath)
				if err != nil {
					t.Fatal(err)
				}
				repeated, cededAgain, err := commitPlaceChanges(
					context.Background(), fixture.binding, fixture.raw, fixture.env,
					[]marketplace.ResolvedPlacePackage{selected}, true, false,
				)
				stateAfterRepeat, readErr := os.ReadFile(statePath)
				if err != nil || len(repeated.Changed) != 0 || len(cededAgain) != 0 ||
					readErr != nil || !bytes.Equal(stateAfterRepeat, stateBeforeRepeat) {
					t.Fatalf("repeat deselection = %#v ceded=%v err=%v stateRead=%v", repeated, cededAgain, err, readErr)
				}
				if _, err := os.Lstat(sampleDir); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("repeat deselection recreated directory: %v", err)
				}
			}
		})
	}
}

// spec: target-profile-place/deselection-retires-owned-files-and-cedes-edits
func TestCommitPlaceDeselection(t *testing.T) {
	t.Run("commits only deselected package files", func(t *testing.T) {
		fixture, _, selected := installPlaceDeselectionPackages(t)
		editedPath := filepath.Join(fixture.root, "mods", "sample", "edit.md")
		editedBytes := []byte("edited by user\n")
		if err := os.WriteFile(editedPath, editedBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		missingPath := filepath.Join(fixture.root, "mods", "sample", "missing.md")
		if err := os.Remove(missingPath); err != nil {
			t.Fatal(err)
		}
		userPath := filepath.Join(fixture.root, "mods", "sample", "user.txt")
		userBytes := []byte("unowned\n")
		if err := os.WriteFile(userPath, userBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		removePath := filepath.Join(fixture.root, "mods", "sample", "remove.md")
		_, ceded, err := commitPlaceChanges(
			context.Background(), fixture.binding, fixture.raw, fixture.env,
			[]marketplace.ResolvedPlacePackage{selected}, true, false,
		)
		if err != nil {
			t.Fatalf("commit deselection: %v", err)
		}
		if !slices.Equal(ceded, []string{"mods/sample/edit.md", "mods/sample/missing.md"}) {
			t.Fatalf("deselection ceded paths = %v", ceded)
		}
		if _, err := os.Stat(removePath); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("unchanged deselected file remains: %v", err)
		}
		if got, err := os.ReadFile(editedPath); err != nil || !bytes.Equal(got, editedBytes) {
			t.Fatalf("edited deselected file changed: %q, %v", got, err)
		}
		if got, err := os.ReadFile(userPath); err != nil || !bytes.Equal(got, userBytes) {
			t.Fatalf("unowned file changed: %q, %v", got, err)
		}
		owner, snapshot := openPlacePublishOwnership(t, fixture)
		projection, err := owner.PlaceFromSnapshot(snapshot)
		if err != nil || len(projection.Packages) != 1 || projection.Packages[0].Name != selected.Pin.Name {
			t.Fatalf("post-deselection ownership = %#v, %v", projection, err)
		}
		repeated, cededAgain, err := commitPlaceChanges(
			context.Background(), fixture.binding, fixture.raw, fixture.env,
			[]marketplace.ResolvedPlacePackage{selected}, true, false,
		)
		if err != nil || len(repeated.Changed) != 0 || len(cededAgain) != 0 {
			t.Fatalf("repeat deselection commit = %#v ceded=%v err=%v", repeated, cededAgain, err)
		}
		if _, err := os.Lstat(missingPath); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("missing ceded file reappeared on repeat selection: %v", err)
		}
		statePath := owner.StateFile()
		stateBefore, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatal(err)
		}
		claimant := resolvedPlacePackageNamedForPublish(t, fixture, "claimant", []targetprofile.PackageFile{
			{
				SourcePath: "payload/edit.md", DestinationPath: "mods/sample/edit.md",
				Mode: 0o644, Bytes: editedBytes,
			},
			{
				SourcePath: "payload/missing.md", DestinationPath: "mods/sample/missing.md",
				Mode: 0o644, Bytes: []byte("missing\n"),
			},
		})
		if _, err := CommitPlaceUpserts(
			context.Background(), fixture.binding, fixture.raw, fixture.env,
			[]marketplace.ResolvedPlacePackage{selected, claimant},
		); err == nil || !strings.Contains(err.Error(), "mods/sample/edit.md") {
			t.Fatalf("claim of ceded user file = %v, want refusal naming mods/sample/edit.md", err)
		}
		if got, err := os.ReadFile(editedPath); err != nil || !bytes.Equal(got, editedBytes) {
			t.Fatalf("failed claimant changed edited file: %q, %v", got, err)
		}
		if _, err := os.Lstat(missingPath); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("failed claimant created previously missing file: %v", err)
		}
		if got, err := os.ReadFile(statePath); err != nil || !bytes.Equal(got, stateBefore) {
			t.Fatalf("failed claimant changed ownership generation: %v", err)
		}
	})

	t.Run("retiring paths remain reserved against selected upserts", func(t *testing.T) {
		fixture, _, selected := installPlaceDeselectionPackages(t)
		ownedPath := filepath.Join(fixture.root, "mods", "sample", "remove.md")
		before, err := os.ReadFile(ownedPath)
		if err != nil {
			t.Fatal(err)
		}
		statePath := filepath.Join(fixture.state, "ownership", ownership.RootKey(fixture.binding.CanonicalRoot), "state.json")
		stateBefore, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatal(err)
		}
		collision := resolvedPlacePackageNamedForPublish(t, fixture, selected.Pin.Name, []targetprofile.PackageFile{
			{SourcePath: "payload/selected.md", DestinationPath: "mods/selected/selected.md", Mode: 0o644, Bytes: []byte("selected\n")},
			{SourcePath: "payload/collision.md", DestinationPath: "mods/sample/remove.md", Mode: 0o644, Bytes: []byte("collision\n")},
		})
		_, _, err = commitPlaceChanges(
			context.Background(), fixture.binding, fixture.raw, fixture.env,
			[]marketplace.ResolvedPlacePackage{collision}, true, false,
		)
		if err == nil {
			t.Fatal("selected upsert adopted a retiring package path")
		}
		if got, readErr := os.ReadFile(ownedPath); readErr != nil || !bytes.Equal(got, before) {
			t.Fatalf("reserved file changed on refusal: %q, %v", got, readErr)
		}
		if got, readErr := os.ReadFile(statePath); readErr != nil || !bytes.Equal(got, stateBefore) {
			t.Fatalf("ownership changed on collision refusal: %v", readErr)
		}
	})

	t.Run("missing receipt and changed profile never prune", func(t *testing.T) {
		for _, scenario := range []string{"missing receipt", "changed profile"} {
			t.Run(scenario, func(t *testing.T) {
				fixture, _, _ := installPlaceDeselectionPackages(t)
				path := filepath.Join(fixture.root, "mods", "sample", "remove.md")
				fileBefore, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				statePath := filepath.Join(fixture.state, "ownership", ownership.RootKey(fixture.binding.CanonicalRoot), "state.json")
				stateBefore, err := os.ReadFile(statePath)
				if err != nil {
					t.Fatal(err)
				}
				binding := fixture.binding
				if scenario == "missing receipt" {
					receipts, globErr := filepath.Glob(filepath.Join(fixture.state, "target-approval-*.json"))
					if globErr != nil || len(receipts) == 0 {
						t.Fatalf("approval receipts = %v, %v", receipts, globErr)
					}
					for _, receipt := range receipts {
						if err := os.Remove(receipt); err != nil {
							t.Fatal(err)
						}
					}
				} else {
					binding.Profile.RevisionDigest = "sha256:" + strings.Repeat("9", 64)
				}
				_, _, err = commitPlaceChanges(
					context.Background(), binding, fixture.raw, fixture.env, nil, true, false,
				)
				if err == nil {
					t.Fatal("invalid retirement authority was accepted")
				}
				if got, readErr := os.ReadFile(path); readErr != nil || !bytes.Equal(got, fileBefore) {
					t.Fatalf("invalid authority pruned file: %q, %v", got, readErr)
				}
				if got, readErr := os.ReadFile(statePath); readErr != nil || !bytes.Equal(got, stateBefore) {
					t.Fatalf("invalid authority changed ownership: %v", readErr)
				}
			})
		}
	})

	t.Run("empty selection prunes only in explicit mode", func(t *testing.T) {
		fixture, _, _ := installPlaceDeselectionPackages(t)
		removePath := filepath.Join(fixture.root, "mods", "sample", "remove.md")
		if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(removePath); err != nil {
			t.Fatalf("upsert-only empty input changed installation: %v", err)
		}
		if _, ceded, err := commitPlaceChanges(
			context.Background(), fixture.binding, fixture.raw, fixture.env, nil, true, false,
		); err != nil || len(ceded) != 0 {
			t.Fatalf("explicit empty-selection commit ceded=%v err=%v", ceded, err)
		}
		if _, err := os.Stat(removePath); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("explicit empty selection did not retire package: %v", err)
		}
		owner, snapshot := openPlacePublishOwnership(t, fixture)
		projection, err := owner.PlaceFromSnapshot(snapshot)
		if err != nil || len(projection.Packages) != 0 {
			t.Fatalf("empty-selection ownership = %#v, %v", projection, err)
		}
	})
}

func TestObservePlaceChangesUsesRealReadForSelectedOtherRevision(t *testing.T) {
	rootPath := t.TempDir()
	path := "mods/sample/guide.md"
	absolutePath := filepath.Join(rootPath, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(absolutePath), 0o755); err != nil {
		t.Fatal(err)
	}
	actual := []byte("operator edit\n")
	if err := os.WriteFile(absolutePath, actual, 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := fsboundary.OpenDir(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	prior := ownership.PlacePackage{
		ID: "package-id",
		Binding: targetprofile.Binding{
			ProfileIdentity: targetprofile.Identity{
				TargetID: "invented-app", SourceID: "builtin:agent-marketplace",
				RevisionDigest: "sha256:" + strings.Repeat("1", 64),
			},
		},
		Files: []ownership.PlaceFile{{Path: path, Digest: ownership.Digest([]byte("recorded\n")), Mode: 0o644}},
	}
	selectedProfile := targetprofile.Identity{
		TargetID: "invented-app", SourceID: "builtin:agent-marketplace",
		RevisionDigest: "sha256:" + strings.Repeat("2", 64),
	}
	upsert := prior
	upsert.Binding.ProfileIdentity = selectedProfile
	upsert.Files = []ownership.PlaceFile{{Path: path, Digest: ownership.Digest([]byte("desired\n")), Mode: 0o644}}
	observed, err := observePlaceChanges(
		root,
		ownership.PlaceProjection{Packages: []ownership.PlacePackage{prior}},
		map[string]placeUpsert{"package-id": {owner: upsert}},
		map[string]struct{}{"package-id": {}},
		selectedProfile,
		placeRetirementPlan{},
	)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := observed[path]
	if !ok || got.Digest != ownership.Digest(actual) || got.Mode.Perm() != 0o600 {
		t.Fatalf("selected prior-revision observation = %#v, want actual edited bytes/mode", got)
	}
}

func installPlaceDeselectionPackages(
	t *testing.T,
) (placeAdmissionFixture, marketplace.ResolvedPlacePackage, marketplace.ResolvedPlacePackage) {
	t.Helper()
	fixture := newPlaceAdmissionFixture(t)
	setPlacePublishEnvironment(t, fixture)
	if err := targetprofile.RecordApproval(fixture.binding); err != nil {
		t.Fatal(err)
	}
	retiring := resolvedPlacePackageForPublishWithFiles(t, fixture, []targetprofile.PackageFile{
		{SourcePath: "payload/remove.md", DestinationPath: "mods/sample/remove.md", Mode: 0o644, Bytes: []byte("remove\n")},
		{SourcePath: "payload/edit.md", DestinationPath: "mods/sample/edit.md", Mode: 0o644, Bytes: []byte("owned\n")},
		{SourcePath: "payload/missing.md", DestinationPath: "mods/sample/missing.md", Mode: 0o644, Bytes: []byte("missing\n")},
	})
	selected := resolvedPlacePackageNamedForPublish(t, fixture, "selected", []targetprofile.PackageFile{{
		SourcePath: "payload/selected.md", DestinationPath: "mods/selected/selected.md",
		Mode: 0o644, Bytes: []byte("selected\n"),
	}})
	if _, err := CommitPlaceUpserts(
		context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{retiring, selected},
	); err != nil {
		t.Fatalf("install deselection packages: %v", err)
	}
	return fixture, retiring, selected
}

func resolvedPlacePackageNamedForPublish(
	t *testing.T,
	fixture placeAdmissionFixture,
	name string,
	files []targetprofile.PackageFile,
) marketplace.ResolvedPlacePackage {
	t.Helper()
	return resolvedPlacePackageKindForPublish(t, fixture, "invented-app/mod", name, files)
}

func resolvedPlacePackageForPublish(t *testing.T, fixture placeAdmissionFixture) marketplace.ResolvedPlacePackage {
	t.Helper()
	return resolvedPlacePackageForPublishWithFiles(t, fixture, []targetprofile.PackageFile{{
		SourcePath: "payload/guide.md", DestinationPath: "mods/sample/guide.md",
		Mode: 0o644, Bytes: []byte("fixture package\n"),
	}})
}

func resolvedPlacePackageForPublishWithFiles(t *testing.T, fixture placeAdmissionFixture, files []targetprofile.PackageFile) marketplace.ResolvedPlacePackage {
	t.Helper()
	return resolvedPlacePackageKindForPublish(t, fixture, "invented-app/mod", "sample", files)
}

func resolvedPlacePackageKindForPublish(
	t *testing.T,
	fixture placeAdmissionFixture,
	kind, name string,
	files []targetprofile.PackageFile,
) marketplace.ResolvedPlacePackage {
	t.Helper()
	entry := fixture.config.Marketplaces[0]
	pin := entry.Resources[1]
	if pin.Kind != "invented-app/mod" {
		t.Fatalf("fixture package pin = %+v", pin)
	}
	pin.Kind, pin.Name = kind, name
	hostBinding, err := targetprofile.BuildBinding(fixture.identity, files)
	if err != nil {
		t.Fatal(err)
	}
	pin.Digest = hostBinding.PackageContentDigest
	pin.Revision = hostBinding.PackageContentDigest
	pin.LockHostPackageIdentity = hostBinding
	coordinate := store.ResourceCoordinate{
		Marketplace: store.MarketplaceID(entry.InstanceID), Registry: store.RegistryID(pin.RegistryID),
		Kind: pin.Kind, Name: pin.Name,
	}
	archiveDigest := store.ArchiveDigest("sha256:" + strings.Repeat("c", 64))
	pin.LockArchiveDigest = string(archiveDigest)
	assessment := store.ResourceAssessment{
		Coordinate: coordinate, ContentDigest: store.RevisionDigest(hostBinding.PackageContentDigest),
		AnalyzerVersion: "fixture-analyzer", PolicyDigest: store.PolicyDigest("sha256:" + strings.Repeat("d", 64)),
		Decision:                 store.AssessmentDecisionAllow,
		InspectionManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("e", 64)),
		AssessedAt:               time.Unix(1, 0).UTC(),
		HostPackageIdentity:      &hostBinding,
	}
	assessment, err = store.FinalizeResourceAssessment(assessment)
	if err != nil {
		t.Fatal(err)
	}
	pin.LockAssessmentDigest = string(assessment.AssessmentDigest)
	return marketplace.ResolvedPlacePackage{
		Entry: entry, Pin: pin, Files: files,
		Revision: store.AssessedResourceRevision{
			ResourceRevision: store.ResourceRevision{
				Coordinate: coordinate, ContentDigest: store.RevisionDigest(hostBinding.PackageContentDigest),
				ArchiveDigest: archiveDigest, Requires: "",
			},
			Assessment: assessment,
		},
	}
}

func setPlacePublishEnvironment(t *testing.T, fixture placeAdmissionFixture) {
	t.Helper()
	t.Setenv("HOME", fixture.env.Home)
	t.Setenv("XDG_STATE_HOME", filepath.Dir(fixture.state))
	t.Setenv("INVENTED_APP_HOME", fixture.root)
}

func assertPlacePublishPathAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unexpected place state path %s: %v", path, err)
	}
}

func assertPlacePublishFile(t *testing.T, path string, want []byte, mode fs.FileMode) {
	t.Helper()
	got, err := os.ReadFile(path)
	info, statErr := os.Stat(path)
	if err != nil || statErr != nil || !bytes.Equal(got, want) || info.Mode().Perm() != mode {
		t.Fatalf("place file = %q mode=%v read=%v stat=%v; want %q mode=%o", got, info, err, statErr, want, mode)
	}
}

func openPlacePublishOwnership(t *testing.T, fixture placeAdmissionFixture) (*ownership.Store, ownership.StateSnapshot) {
	t.Helper()
	store, err := ownership.Open(fixture.binding.CanonicalRoot, ownership.WithStateRoot(fixture.binding.CanonicalStateRoot))
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := store.SnapshotState()
	if err != nil {
		t.Fatal(err)
	}
	return store, snapshot
}

func TestSyncPlaceCommitToleratesUnownedCollision(t *testing.T) {
	fixture := newPlaceAdmissionFixture(t)
	setPlacePublishEnvironment(t, fixture)
	if err := targetprofile.RecordApproval(fixture.binding); err != nil {
		t.Fatal(err)
	}
	// collide is already owned at v1; v2 adds a path that an unmanaged file
	// occupies, so the whole resource must roll back to its prior owner.
	collideV1 := resolvedPlacePackageNamedForPublish(t, fixture, "collide", []targetprofile.PackageFile{
		{SourcePath: "payload/keep.md", DestinationPath: "mods/collide/keep.md", Mode: 0o644, Bytes: []byte("keep\n")},
	})
	if _, err := CommitPlaceUpserts(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{collideV1}); err != nil {
		t.Fatalf("seed prior collide owner: %v", err)
	}
	colliding := filepath.Join(fixture.root, "mods", "collide", "guide.md")
	if err := os.WriteFile(colliding, []byte("unmanaged bytes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	collide := resolvedPlacePackageNamedForPublish(t, fixture, "collide", []targetprofile.PackageFile{
		{SourcePath: "payload/keep.md", DestinationPath: "mods/collide/keep.md", Mode: 0o644, Bytes: []byte("keep\n")},
		{SourcePath: "payload/collide.md", DestinationPath: "mods/collide/guide.md", Mode: 0o644, Bytes: []byte("collide\n")},
	})
	sibling := resolvedPlacePackageNamedForPublish(t, fixture, "sibling", []targetprofile.PackageFile{
		{SourcePath: "payload/sibling.md", DestinationPath: "mods/sibling/guide.md", Mode: 0o644, Bytes: []byte("sibling\n")},
	})

	// Direct publish keeps the whole-resource refusal.
	if _, _, err := commitPlaceChanges(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{collide, sibling}, true, false); err == nil ||
		!strings.Contains(err.Error(), "place upsert refused") {
		t.Fatalf("direct publish collision error = %v; want place upsert refused", err)
	}

	committed, _, err := commitPlaceChanges(context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{collide, sibling}, true, true)
	if err != nil {
		t.Fatalf("sync collision commit = %v", err)
	}
	if !slices.Contains(committed.Changed, "mods/sibling/guide.md") || slices.Contains(committed.Changed, "mods/collide/guide.md") {
		t.Fatalf("sync collision changed paths = %#v; want sibling only", committed.Changed)
	}
	collideID := placePackageID(collide.Entry.URL, store.ResourceCoordinate{
		Marketplace: store.MarketplaceID(collide.Entry.InstanceID), Registry: store.RegistryID(collide.Pin.RegistryID),
		Kind: collide.Pin.Kind, Name: collide.Pin.Name,
	})
	if len(committed.refused[collideID]) == 0 {
		t.Fatalf("sync collision refusals = %#v; want %s recorded", committed.refused, collideID)
	}
	if !slices.ContainsFunc(committed.Warnings, func(w string) bool {
		return strings.Contains(w, "target.place.collision:") && strings.Contains(w, collideID)
	}) {
		t.Fatalf("sync collision warnings = %#v; want target.place.collision evidence", committed.Warnings)
	}
	assertPlacePublishFile(t, colliding, []byte("unmanaged bytes\n"), 0o644)
	assertPlacePublishFile(t, filepath.Join(fixture.root, "mods", "sibling", "guide.md"), []byte("sibling\n"), 0o644)
	owner, snapshot := openPlacePublishOwnership(t, fixture)
	projection, err := owner.PlaceFromSnapshot(snapshot)
	if err != nil || len(projection.Packages) != 2 {
		t.Fatalf("post-collision ownership = %#v, %v; want prior collide and sibling", projection, err)
	}
	var restored *ownership.PlacePackage
	for i := range projection.Packages {
		if projection.Packages[i].Name == "collide" {
			restored = &projection.Packages[i]
		}
	}
	if restored == nil || len(restored.Files) != 1 || restored.Files[0].Path != "mods/collide/keep.md" {
		t.Fatalf("refused collide projection = %#v; want prior v1 owner with keep.md only", restored)
	}
}

func TestVerifyGuidedPlaceOwnershipRequiresExactBinding(t *testing.T) {
	fixture := newPlaceAdmissionFixture(t)
	setPlacePublishEnvironment(t, fixture)
	if err := targetprofile.RecordApproval(fixture.binding); err != nil {
		t.Fatal(err)
	}
	profile, err := targetprofile.Parse(fixture.raw, fixture.identity)
	if err != nil {
		t.Fatal(err)
	}
	pkg := resolvedPlacePackageForPublish(t, fixture)
	prepared := marketplace.PreparedScopedInstall{Entry: pkg.Entry, Resource: pkg.Revision}
	place := &preparedGuidedPlaceInstall{binding: fixture.binding, profile: profile}

	// Before any real commit there is no owned package to project.
	if err := verifyGuidedPlaceOwnership("invented-app", "mod", prepared, place); err == nil ||
		!strings.Contains(err.Error(), "target.place.install-incomplete") {
		t.Fatalf("pre-commit ownership verify = %v; want target.place.install-incomplete", err)
	}

	if _, err := CommitPlaceUpserts(
		context.Background(), fixture.binding, fixture.raw, fixture.env,
		[]marketplace.ResolvedPlacePackage{pkg},
	); err != nil {
		t.Fatalf("commit selected package: %v", err)
	}
	if err := verifyGuidedPlaceOwnership("invented-app", "mod", prepared, place); err != nil {
		t.Fatalf("exact ownership verify after commit: %v", err)
	}

	// The identical coordinate and installation with a different verified
	// package binding must be refused.
	mismatched := prepared
	altered := *prepared.Resource.Assessment.HostPackageIdentity
	altered.PackageContentDigest = "sha256:" + strings.Repeat("9", 64)
	mismatched.Resource.Assessment.HostPackageIdentity = &altered
	if err := verifyGuidedPlaceOwnership("invented-app", "mod", mismatched, place); err == nil ||
		!strings.Contains(err.Error(), "target.place.install-incomplete") {
		t.Fatalf("binding-mismatched ownership verify = %v; want target.place.install-incomplete", err)
	}
}
