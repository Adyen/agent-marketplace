package materialize

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
)

func aggregateTestProfile(t *testing.T) (targetprofile.Profile, targetprofile.Identity) {
	t.Helper()
	raw, identity, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatal(err)
	}
	profile, err := targetprofile.Parse(raw, identity)
	if err != nil {
		t.Fatal(err)
	}
	return profile, identity
}

func aggregateTestPackage(identity targetprofile.Identity, kind, role, source, fragment string) ProfileAggregatePackage {
	return ProfileAggregatePackage{
		ID: strings.Repeat("a", 64), Kind: "herdr-app/" + kind, ProfileDigest: identity.RevisionDigest,
		Files: []targetprofile.PackageFile{{
			SourcePath: source, DestinationPath: map[string]string{"keys": "keys.json", "programs": "programs.json"}[role],
			Aggregate: role, Bytes: []byte(fragment),
		}},
	}
}

// spec: target-profile-aggregates/cross-package-key-conflict-refuses-both-packages-independent-of-order
func TestAggregateCrossPackageConflictRefusesBothIndependentOfOrder(t *testing.T) {
	profile, identity := aggregateTestProfile(t)
	first := aggregateTestPackage(identity, "shortcuts", "keys", "keys.json",
		`{"global":{"shared":{"key":"alt+x"}}}`)
	second := aggregateTestPackage(identity, "shortcuts", "keys", "keys.json",
		`{"global":{"shared":{"key":"alt+y"}}}`)
	second.ID = strings.Repeat("b", 64)
	documents := map[string]ProfileAggregateDocument{"keys.json": {}}
	forward, err := PlanProfileAggregates(profile,
		[]ProfileAggregatePackage{first, second}, nil, nil, documents, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	reverse, err := PlanProfileAggregates(profile,
		[]ProfileAggregatePackage{second, first}, nil, nil, documents, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(forward.Writes) != 0 || len(forward.Entries) != 0 ||
		len(forward.Refused[first.ID]) == 0 || len(forward.Refused[second.ID]) == 0 ||
		!reflect.DeepEqual(forward.Refused, reverse.Refused) {
		t.Fatalf("cross-package plans forward=%#v reverse=%#v", forward, reverse)
	}
}

// spec: target-profile-aggregates/cross-package-key-conflict-refuses-both-packages-independent-of-order
func TestAggregatePatchBytesDoNotDependOnPackageOrder(t *testing.T) {
	profile, identity := aggregateTestProfile(t)
	packages := []ProfileAggregatePackage{
		aggregateTestPackage(identity, "shortcuts", "keys", "keys.json",
			`{"global":{"z":{"key":"alt+z"},"a":{"key":"alt+a"}},"terminal":{"middle":{"key":"alt+m"}}}`),
		aggregateTestPackage(identity, "shortcuts", "keys", "keys.json",
			`{"global":{"m":{"key":"alt+m"}},"layout:sample":{"last":{"key":"alt+l"}}}`),
	}
	packages[0].ID = strings.Repeat("a", 64)
	packages[1].ID = strings.Repeat("b", 64)
	documents := map[string]ProfileAggregateDocument{
		"keys.json": {Bytes: []byte(`{"global":{"existing":{"key":"alt+e"}}}`), Exists: true},
	}
	for range 8 {
		forward, err := PlanProfileAggregates(profile, packages, nil, nil, documents, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		reversed, err := PlanProfileAggregates(profile,
			[]ProfileAggregatePackage{packages[1], packages[0]}, nil, nil, documents, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(forward.Refused) != 0 || len(reversed.Refused) != 0 ||
			!bytes.Equal(forward.Writes["keys.json"], reversed.Writes["keys.json"]) {
			t.Fatalf("aggregate patch bytes changed with package order:\nforward: %s\nreversed: %s\nrefused: %#v / %#v",
				forward.Writes["keys.json"], reversed.Writes["keys.json"], forward.Refused, reversed.Refused)
		}
	}
}

// spec: target-profile-aggregates/unowned-same-key-entry-survives-even-when-bytes-match
// spec: materialization/colliding-aggregate-fragment-refuses-the-package-as-a-unit-before-file-writes
func TestAggregatePreservesUnownedSameKey(t *testing.T) {
	profile, identity := aggregateTestProfile(t)
	pkg := aggregateTestPackage(identity, "shortcuts", "keys", "keys.json",
		`{"global":{"same":{"key":"alt+x"}}}`)
	current := []byte(`{"global":{"same":{"key":"alt+x"}}}`)
	plan, err := PlanProfileAggregates(profile, []ProfileAggregatePackage{pkg}, nil, nil,
		map[string]ProfileAggregateDocument{"keys.json": {Bytes: current, Exists: true}}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Refused[pkg.ID]) == 0 || len(plan.Writes) != 0 || len(plan.Entries) != 0 {
		t.Fatalf("unmanaged same-key plan = %#v", plan)
	}
	if string(current) != `{"global":{"same":{"key":"alt+x"}}}` {
		t.Fatalf("unmanaged input changed: %s", current)
	}
}

// spec: target-profile-aggregates/edited-or-deleted-cede-entry-is-preserved-and-not-re-added-on-later-sync
// spec: target-profile-aggregates/re-adding-a-ceded-entry-requires-package-removal-and-reinstall
func TestAggregateEditCedeAndReadd(t *testing.T) {
	profile, identity := aggregateTestProfile(t)
	pkg := aggregateTestPackage(identity, "shortcuts", "keys", "keys.json",
		`{"global":{"binding":{"key":"alt+x"}}}`)
	installed, err := PlanProfileAggregates(profile, []ProfileAggregatePackage{pkg}, nil, nil,
		map[string]ProfileAggregateDocument{"keys.json": {}}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(installed.Writes["keys.json"]) == 0 || len(installed.Entries) != 1 {
		t.Fatalf("initial aggregate plan = %#v", installed)
	}
	edited := []byte(`{"global":{"binding":{"key":"user"}}}`)
	cases := []struct {
		name     string
		document ProfileAggregateDocument
	}{
		{name: "edited entry", document: ProfileAggregateDocument{Bytes: edited, Exists: true}},
		{name: "deleted entry", document: ProfileAggregateDocument{Bytes: []byte(`{"global":{}}`), Exists: true}},
		{name: "aggregate file absent"},
	}
	var editedCeded ProfileAggregatePlan
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			documents := map[string]ProfileAggregateDocument{"keys.json": tc.document}
			ceded, err := PlanProfileAggregates(profile, []ProfileAggregatePackage{pkg}, installed.Entries, nil,
				documents, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			if len(ceded.Writes) != 0 || len(ceded.Entries) != 0 || len(ceded.Tombstones) != 1 ||
				ceded.Tombstones[0].PackageID != pkg.ID || ceded.Tombstones[0].File != "keys.json" ||
				ceded.Tombstones[0].Container != "global" || ceded.Tombstones[0].Key != "binding" ||
				!slices.Contains(ceded.CededEntries, "keys.json/global/binding") {
				t.Fatalf("cede plan = %#v", ceded)
			}
			repeated, err := PlanProfileAggregates(profile, []ProfileAggregatePackage{pkg}, nil,
				ceded.Tombstones, documents, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			if len(repeated.Writes) != 0 || len(repeated.Entries) != 0 || len(repeated.Tombstones) != 1 {
				t.Fatalf("later sync re-added ceded entry: %#v", repeated)
			}
			if tc.name == "edited entry" {
				editedCeded = ceded
			}
		})
	}
	removed := map[string]struct{}{pkg.ID: {}}
	retired, err := PlanProfileAggregates(profile, nil, installed.Entries, editedCeded.Tombstones,
		map[string]ProfileAggregateDocument{"keys.json": {Bytes: edited, Exists: true}}, removed, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(retired.Entries) != 0 || len(retired.Tombstones) != 0 || len(retired.Writes) != 0 || len(retired.CededEntries) != 1 {
		t.Fatalf("retirement plan = %#v", retired)
	}
	reinstalled, err := PlanProfileAggregates(profile, []ProfileAggregatePackage{pkg}, retired.Entries, retired.Tombstones,
		map[string]ProfileAggregateDocument{"keys.json": {Bytes: edited, Exists: true}}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(reinstalled.Refused[pkg.ID]) == 0 || len(reinstalled.Writes) != 0 {
		t.Fatalf("reinstall collision plan = %#v", reinstalled)
	}
	absentReinstall, err := PlanProfileAggregates(profile, []ProfileAggregatePackage{pkg}, retired.Entries, retired.Tombstones,
		map[string]ProfileAggregateDocument{"keys.json": {Bytes: []byte(`{"global":{}}`), Exists: true}}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	var written map[string]map[string]map[string]string
	if err := json.Unmarshal(absentReinstall.Writes["keys.json"], &written); err != nil {
		t.Fatalf("decode absent-key reinstall = %s, %v", absentReinstall.Writes["keys.json"], err)
	}
	if len(absentReinstall.Entries) != 1 || len(absentReinstall.Refused[pkg.ID]) != 0 ||
		written["global"]["binding"]["key"] != "alt+x" {
		t.Fatalf("absent-key reinstall plan = %#v, written=%#v", absentReinstall, written)
	}
}

// spec: herdr-app-target/herdr-icons-and-shortcuts-merge-without-disturbing-unkeyed-program-lists
func TestUnkeyedProgramListRemainsUnmanaged(t *testing.T) {
	profile, identity := aggregateTestProfile(t)
	pkg := aggregateTestPackage(identity, "icons", "programs", "programs.json",
		`{"programs":{"theme":{"icon":"icons/theme.svg"}}}`)
	current := []byte("{\n  \"shells\": [{\"name\":\"user-shell\"}],\n  \"interpreters\": [{\"name\":\"user-interpreter\"}],\n  \"programs\": {}\n}\n")
	plan, err := PlanProfileAggregates(profile, []ProfileAggregatePackage{pkg}, nil, nil,
		map[string]ProfileAggregateDocument{"programs.json": {Bytes: current, Exists: true}}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	updated := string(plan.Writes["programs.json"])
	for _, want := range []string{`"shells": [{"name":"user-shell"}]`, `"interpreters": [{"name":"user-interpreter"}]`, `"theme": {"icon":"icons/theme.svg"}`} {
		if !strings.Contains(updated, want) {
			t.Fatalf("patched programs.json lacks %q: %s", want, updated)
		}
	}
	if strings.Contains(updated, `"shells": []`) || strings.Contains(updated, `"interpreters": []`) {
		t.Fatalf("unkeyed program lists changed: %s", updated)
	}
	if len(plan.Entries) != 1 || plan.Entries[0].Entry.Container != "programs" {
		t.Fatalf("program ownership = %#v", plan.Entries)
	}
}

// spec: target-profile-aggregates/drifted-or-deleted-restore-entry-is-restored-on-sync
func TestAggregateRestorePolicyReplacesDrift(t *testing.T) {
	profile, identity := aggregateTestProfile(t)
	pkg := aggregateTestPackage(identity, "icons", "programs", "programs.json",
		`{"programs":{"theme":{"icon":"icons/theme.svg"}}}`)
	first, err := PlanProfileAggregates(profile, []ProfileAggregatePackage{pkg}, nil, nil,
		map[string]ProfileAggregateDocument{"programs.json": {}}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		raw  []byte
	}{
		{name: "edited entry", raw: []byte(`{"programs":{"theme":{"icon":"user"},"other":{"icon":"other.svg"}}}`)},
		{name: "deleted entry", raw: []byte(`{"programs":{"other":{"icon":"other.svg"}}}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			next, err := PlanProfileAggregates(profile, []ProfileAggregatePackage{pkg}, first.Entries, nil,
				map[string]ProfileAggregateDocument{"programs.json": {Bytes: tc.raw, Exists: true}}, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			updated := next.Writes["programs.json"]
			if len(updated) == 0 || !strings.Contains(string(updated), `"icons/theme.svg"`) ||
				!strings.Contains(string(updated), `"other.svg"`) || len(next.Tombstones) != 0 ||
				len(next.Entries) != 1 ||
				next.Entries[0].Entry.ValueDigest == ownership.Digest([]byte(`{"icon":"user"}`)) {
				t.Fatalf("restore plan = %#v; updated document %s", next, updated)
			}
			repeated, err := PlanProfileAggregates(profile, []ProfileAggregatePackage{pkg}, next.Entries, nil,
				map[string]ProfileAggregateDocument{"programs.json": {Bytes: updated, Exists: true}}, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			if len(repeated.Writes) != 0 || len(repeated.Tombstones) != 0 || len(repeated.Entries) != 1 {
				t.Fatalf("later sync changed restored entry: %#v", repeated)
			}
		})
	}
}
