package pipeline

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

func TestSyncPlaceUpsertsOnlineThenOffline(t *testing.T) {
	fixture := newPlaceAdmissionFixture(t)
	setPlacePublishEnvironment(t, fixture)
	distinctRoot := filepath.Join(fixture.env.Home, ".config", "distinct-app")
	if err := os.MkdirAll(distinctRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		left, right string
		want        bool
	}{
		{left: fixture.root, right: fixture.root, want: true},
		{left: fixture.env.Home, right: fixture.root, want: true},
		{left: fixture.root, right: distinctRoot, want: false},
	} {
		overlap, err := placeSyncRootsOverlap(test.left, test.right)
		if err != nil || overlap != test.want {
			t.Fatalf("placeSyncRootsOverlap(%q, %q) = %t, %v; want %t", test.left, test.right, overlap, err, test.want)
		}
	}
	pkg := resolvedPlacePackageForPublish(t, fixture)
	artifact, err := hccartifact.NewPlaceArtifact(pkg.Pin.Kind, pkg.Pin.Name, fixture.identity, pkg.Files)
	if err != nil {
		t.Fatal(err)
	}
	_, placeholder, archiveDigest, err := hccartifact.EncodeArchives(artifact)
	if err != nil {
		t.Fatal(err)
	}
	pkg.Pin.LockArchiveDigest = string(archiveDigest)
	pkg.Revision.ArchiveDigest = store.ArchiveDigest(archiveDigest)
	pkg.Revision.Occurrence = store.ResourceOccurrence{
		Coordinate: pkg.Revision.Coordinate, ContentDigest: pkg.Revision.ContentDigest,
		Commit: strings.Repeat("1", 40), ManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("f", 64)),
	}

	var wellKnownRequests, revisionRequests, archiveRequests atomic.Int32
	var peer *httptest.Server
	revisionPath := "/api/v1/resources/" + url.PathEscape(string(pkg.Pin.RegistryID)) + "/" + url.PathEscape(pkg.Pin.Kind) + "/" + url.PathEscape(pkg.Pin.Name) +
		"/revisions/" + pkg.Pin.Revision
	archivePath := "/api/v1/archives/sha256/" + strings.TrimPrefix(string(archiveDigest), "sha256:")
	peer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.EscapedPath() {
		case "/.well-known/agent-marketplace.json":
			wellKnownRequests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("market-id", peer.URL))
		case revisionPath:
			revisionRequests.Add(1)
			values := req.Header.Values("X-Agent-Marketplace-Features")
			if len(values) != 1 || values[0] != mpapi.TargetProfilePlaceFeature {
				t.Errorf("resource feature header = %q", values)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(struct {
				store.AssessedResourceRevision
				CurrentAvailability struct {
					Availability string `json:"availability"`
				} `json:"current_availability"`
				Requires []store.ResourceRequirement `json:"requires"`
			}{
				AssessedResourceRevision: pkg.Revision,
				CurrentAvailability: struct {
					Availability string `json:"availability"`
				}{Availability: "available"},
				Requires: []store.ResourceRequirement{},
			})
		case archivePath:
			archiveRequests.Add(1)
			_, _ = w.Write(placeholder)
		default:
			t.Errorf("unexpected request path %q", req.URL.EscapedPath())
			http.NotFound(w, req)
		}
	}))
	defer peer.Close()

	entry := fixture.config.Marketplaces[0]
	entry.URL = peer.URL
	entry.Resources = append([]config.MarketplaceResourcePin(nil), entry.Resources...)
	var packagePinSet bool
	for i := range entry.Resources {
		if entry.Resources[i].Kind == pkg.Pin.Kind && entry.Resources[i].Name == pkg.Pin.Name {
			entry.Resources[i] = pkg.Pin
			packagePinSet = true
		}
	}
	if !packagePinSet {
		t.Fatal("fixture package pin was not present in config")
	}
	fixture.config.Marketplaces = []config.MarketplaceEntry{entry}
	fixture.resolver.HTTPClient = peer.Client()
	cacheRoot := t.TempDir()
	fixture.resolver.Cache = marketplace.NewCache(cacheRoot)

	reader := func(_ context.Context, selected targetprofile.Identity, mode resolver.MarketplaceResolveMode) ([]byte, error) {
		if selected != fixture.identity ||
			(mode != resolver.MarketplaceResolveModeRefresh && mode != resolver.MarketplaceResolveModeCachedNoFetch) {
			t.Fatalf("profile reader identity=%#v mode=%v", selected, mode)
		}
		return append([]byte(nil), fixture.raw...), nil
	}
	ctx := context.Background()
	pending, err := SyncPlaceUpserts(ctx, fixture.config, []string{fixture.identity.TargetID}, fixture.env, reader, fixture.resolver, resolver.MarketplaceResolveModeRefresh)
	if err != nil || len(pending.Pending) != 1 || pending.Pending[0] != fixture.identity || len(pending.Committed) != 0 {
		t.Fatalf("SyncPlaceUpserts without receipt = %#v, %v", pending, err)
	}
	if wellKnownRequests.Load() != 0 || revisionRequests.Load() != 0 || archiveRequests.Load() != 0 {
		t.Fatalf("pending admission issued requests: well-known=%d revision=%d archive=%d",
			wellKnownRequests.Load(), revisionRequests.Load(), archiveRequests.Load())
	}
	if entries, err := os.ReadDir(fixture.root); err != nil || len(entries) != 0 {
		t.Fatalf("pending admission changed target root: %v, %v", entries, err)
	}
	assertPlacePublishPathAbsent(t, filepath.Join(fixture.state, "packages"))
	assertPlacePublishPathAbsent(t, filepath.Join(fixture.state, "ownership"))
	assertPlacePublishPathAbsent(t, filepath.Join(fixture.state, "dependencies"))
	if entries, err := os.ReadDir(cacheRoot); err != nil || len(entries) != 0 {
		t.Fatalf("pending admission changed cache: %v, %v", entries, err)
	}

	if err := targetprofile.RecordApproval(fixture.binding); err != nil {
		t.Fatal(err)
	}
	online, err := SyncPlaceUpserts(ctx, fixture.config, []string{fixture.identity.TargetID}, fixture.env, reader, fixture.resolver, resolver.MarketplaceResolveModeRefresh)
	if err != nil || len(online.Pending) != 0 || len(online.Committed) != 1 || len(online.Committed[fixture.identity.TargetID].Changed) == 0 {
		t.Fatalf("online SyncPlaceUpserts = %#v, %v", online, err)
	}
	if wellKnownRequests.Load() != 1 || revisionRequests.Load() != 1 || archiveRequests.Load() != 1 {
		t.Fatalf("online requests: well-known=%d revision=%d archive=%d, want 1 each",
			wellKnownRequests.Load(), revisionRequests.Load(), archiveRequests.Load())
	}
	targetPath := filepath.Join(fixture.root, pkg.Files[0].DestinationPath)
	assertPlacePublishFile(t, targetPath, pkg.Files[0].Bytes, pkg.Files[0].Mode)
	ownerStore, snapshot := openPlacePublishOwnership(t, fixture)
	statePath := ownerStore.StateFile()
	stateBefore, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	targetInfo, err := os.Stat(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	stateInfo, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ownerStore.PlaceFromSnapshot(snapshot); err != nil {
		t.Fatal(err)
	}

	peer.Close()
	offline, err := SyncPlaceUpserts(ctx, fixture.config, []string{fixture.identity.TargetID}, fixture.env, reader, fixture.resolver, resolver.MarketplaceResolveModeCachedNoFetch)
	if err != nil || len(offline.Pending) != 0 || len(offline.Committed) != 1 || len(offline.Committed[fixture.identity.TargetID].Changed) != 0 {
		t.Fatalf("offline SyncPlaceUpserts = %#v, %v", offline, err)
	}
	targetAfter, err := os.Stat(targetPath)
	stateAfter, readErr := os.ReadFile(statePath)
	stateAfterInfo, statErr := os.Stat(statePath)
	if err != nil || readErr != nil || statErr != nil ||
		!targetInfo.ModTime().Equal(targetAfter.ModTime()) ||
		!stateInfo.ModTime().Equal(stateAfterInfo.ModTime()) ||
		!bytes.Equal(stateBefore, stateAfter) {
		t.Fatalf("offline admission changed output/state: target=%v state=%v read=%v stat=%v", targetAfter, stateAfterInfo, readErr, statErr)
	}
	if wellKnownRequests.Load() != 1 || revisionRequests.Load() != 1 || archiveRequests.Load() != 1 {
		t.Fatalf("offline mode issued HTTP: well-known=%d revision=%d archive=%d",
			wellKnownRequests.Load(), revisionRequests.Load(), archiveRequests.Load())
	}
}

// spec: resource-prerequisites/sidecar-host-prerequisite-is-accepted-and-reported-when-unmet
func TestSyncPlaceUpsertsReportsUnmetHostPrerequisite(t *testing.T) {
	result, _ := syncHerdrPrerequisitePackages(t, false, false)
	var warning *PlaceUnmetRequirementWarning
	if len(result.RequirementWarnings) != 1 || !errors.As(result.RequirementWarnings[0], &warning) {
		t.Fatalf("requirement warnings = %v, want one host prerequisite warning", result.RequirementWarnings)
	}
	if warning.ResourceKind != "herdr-app/layout" || warning.ResourceName != "workspace-bundle" ||
		warning.RequirementKind != "herdr-app/mod" || warning.RequirementName != "pane-switcher" {
		t.Fatalf("host prerequisite warning = %#v", warning)
	}
	if message := warning.Error(); !strings.Contains(message, `herdr-app/layout "workspace-bundle"`) ||
		!strings.Contains(message, `herdr-app/mod "pane-switcher"`) {
		t.Fatalf("host prerequisite message = %q", message)
	}
	if remediation := warning.Remediation(); !strings.Contains(remediation, `herdr-app/mod "pane-switcher"`) {
		t.Fatalf("host prerequisite remediation = %q", remediation)
	}
	matched := filterInstallWarnings(result.RequirementWarnings, []resourceIdentity{{
		placeKind: "herdr-app/layout", name: "workspace-bundle",
	}})
	if len(matched) != 1 || matched[0] != result.RequirementWarnings[0] {
		t.Fatalf("matching install warning filter = %v", matched)
	}
	unmatched := filterInstallWarnings(result.RequirementWarnings, []resourceIdentity{{
		placeKind: "herdr-app/layout", name: "other-layout",
	}})
	if len(unmatched) != 0 {
		t.Fatalf("unrelated install warning filter = %v", unmatched)
	}

	installed, _ := syncHerdrPrerequisitePackages(t, true, false)
	if len(installed.RequirementWarnings) != 0 {
		t.Fatalf("installed host prerequisite warnings = %v, want none", installed.RequirementWarnings)
	}
	refused, repeated := syncHerdrPrerequisitePackages(t, true, true)
	for name, result := range map[string]PlaceSyncResult{"initial": refused, "no-op repeat": repeated} {
		if len(result.AggregateWarnings) == 0 ||
			!strings.Contains(result.AggregateWarnings[0].Error(), "target.place.aggregate-conflict") {
			t.Errorf("%s aggregate warnings = %v, want the refused mod conflict", name, result.AggregateWarnings)
		}
		var unmet *PlaceUnmetRequirementWarning
		foundUnmet := false
		for _, warning := range result.RequirementWarnings {
			if errors.As(warning, &unmet) {
				foundUnmet = true
			}
			if strings.Contains(warning.Error(), "prerequisite-evidence-unavailable") {
				t.Errorf("%s prerequisite warning reports unavailable evidence: %v", name, warning)
			}
		}
		if !foundUnmet || unmet == nil || unmet.ResourceName != "workspace-bundle" ||
			unmet.RequirementName != "pane-switcher" {
			t.Errorf("%s prerequisite warnings = %v, want typed unmet host prerequisite", name, result.RequirementWarnings)
		}
	}
	if got := repeated.Committed["herdr-app"].Changed; len(got) != 0 {
		t.Fatalf("repeated refused sync changed files: %v", got)
	}
}

func syncHerdrPrerequisitePackages(t *testing.T, includeMod, conflictingAggregate bool) (PlaceSyncResult, PlaceSyncResult) {
	t.Helper()
	raw := []byte(`apiVersion: agent-marketplace.io/target-profile/v1
id: herdr-app
label: Herdr App
platforms: [macos, linux]
roots:
  user:
    override: HERDR_APP_HOME
    default:
      macos: {base: home, path: .config/herdr-app}
      linux: {base: home, path: .config/herdr-app}
    allowed_bases: [home]
kinds:
  mod: {deliver: place, into: [mods/]}
  layout: {deliver: place, into: [layouts/]}
`)
	if conflictingAggregate {
		raw = []byte(strings.Replace(string(raw),
			"kinds:\n  mod: {deliver: place, into: [mods/]}\n",
			"aggregates: {keys: {file: keys.json, format: json, fragment: payload/keys.json, containers: [\"mod:*\"], on_edit: cede}}\n"+
				"kinds:\n  mod: {deliver: place, into: [mods/], aggregates: [keys]}\n",
			1,
		))
	}
	digest := sha256.Sum256(raw)
	identity := targetprofile.Identity{
		TargetID: "herdr-app", SourceID: "builtin:agent-marketplace",
		RevisionDigest: "sha256:" + hex.EncodeToString(digest[:]),
	}
	profile, err := targetprofile.Parse(raw, identity)
	if err != nil {
		t.Fatal(err)
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, ".config", "herdr-app")
	state := filepath.Join(home, ".local", "state", "agent-marketplace")
	for _, path := range []string{root, state} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Dir(state))
	t.Setenv("HERDR_APP_HOME", root)
	override := root
	environment := targetprofile.ApprovalEnvironment{
		Platform: "linux", Home: home, CanonicalStateRoot: state, Override: &override,
	}
	binding, err := targetprofile.ResolveApprovalBinding(profile, identity, environment)
	if err != nil {
		t.Fatal(err)
	}
	entry := config.MarketplaceEntry{
		URL: "https://market.example", InstanceID: "market-id", Source: config.UserPersonal,
		Resources: []config.MarketplaceResourcePin{
			{
				RegistryID: "tools-id", RegistrySlug: "tools", Kind: "target-profile", Name: identity.TargetID,
				Revision: identity.RevisionDigest, Digest: identity.RevisionDigest,
				Acquisition: config.MarketplaceAcquisitionMirror, Direct: true, LockProfileIdentity: identity,
			},
			{
				RegistryID: "tools-id", RegistrySlug: "tools", Kind: "invented-app/mod", Name: "sample",
				Acquisition: config.MarketplaceAcquisitionMirror, Direct: true,
			},
		},
	}
	fixture := placeAdmissionFixture{
		raw: raw, identity: identity, binding: binding,
		config: &config.Config{Marketplaces: []config.MarketplaceEntry{entry}},
		env:    environment, root: root, state: state,
	}
	packages := []marketplace.ResolvedPlacePackage{resolvedPlacePackageKindForPublish(
		t, fixture, "herdr-app/layout", "workspace-bundle", []targetprofile.PackageFile{{
			SourcePath: "payload/workspace.json", DestinationPath: "layouts/workspace-bundle.json",
			Mode: 0o644, Bytes: []byte(`{"layout":"workspace"}`),
		}},
	)}
	packages[0].Revision.Requires = `[{"kind":"herdr-app/mod","name":"pane-switcher"}]`
	if includeMod {
		modFiles := []targetprofile.PackageFile{{
			SourcePath: "payload/main.js", DestinationPath: "mods/pane-switcher/main.js",
			Mode: 0o644, Bytes: []byte("export const pane = true\n"),
		}}
		if conflictingAggregate {
			modFiles = append(modFiles, targetprofile.PackageFile{
				SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys",
				Mode: 0o644, Bytes: []byte(`{"mod:pane-switcher":{"user-key":{"key":"alt+x"}}}`),
			})
			if err := os.WriteFile(filepath.Join(root, "keys.json"),
				[]byte(`{"mod:pane-switcher":{"user-key":{"key":"user"}}}`), 0o640); err != nil {
				t.Fatal(err)
			}
		}
		packages = append(packages, resolvedPlacePackageKindForPublish(
			t, fixture, "herdr-app/mod", "pane-switcher", modFiles,
		))
	}

	type revisionResponse struct {
		store.AssessedResourceRevision
		CurrentAvailability struct {
			Availability string `json:"availability"`
		} `json:"current_availability"`
		Requires []store.ResourceRequirement `json:"requires"`
	}
	revisions := make(map[string]revisionResponse, len(packages))
	archives := make(map[string][]byte, len(packages))
	for i := range packages {
		pkg := packages[i]
		artifact, err := hccartifact.NewPlaceArtifact(pkg.Pin.Kind, pkg.Pin.Name, identity, pkg.Files)
		if err != nil {
			t.Fatal(err)
		}
		_, archive, archiveDigest, err := hccartifact.EncodeArchives(artifact)
		if err != nil {
			t.Fatal(err)
		}
		pkg.Pin.LockArchiveDigest = string(archiveDigest)
		pkg.Revision.ArchiveDigest = store.ArchiveDigest(archiveDigest)
		pkg.Revision.Occurrence = store.ResourceOccurrence{
			Coordinate: pkg.Revision.Coordinate, ContentDigest: pkg.Revision.ContentDigest,
			Commit: strings.Repeat("1", 40), ManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("f", 64)),
		}
		revisionPath := "/api/v1/resources/" + url.PathEscape(string(pkg.Pin.RegistryID)) + "/" +
			url.PathEscape(pkg.Pin.Kind) + "/" + url.PathEscape(pkg.Pin.Name) + "/revisions/" + pkg.Pin.Revision
		requires := []store.ResourceRequirement{}
		if pkg.Pin.Name == "workspace-bundle" {
			requires = []store.ResourceRequirement{{Kind: "herdr-app/mod", Name: "pane-switcher"}}
		}
		revision := revisionResponse{
			AssessedResourceRevision: pkg.Revision,
			CurrentAvailability: struct {
				Availability string `json:"availability"`
			}{Availability: "available"},
			Requires: requires,
		}
		revisions[revisionPath] = revision
		archives["/api/v1/archives/sha256/"+strings.TrimPrefix(string(archiveDigest), "sha256:")] = archive
		packages[i] = pkg
	}

	var peer *httptest.Server
	peer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.EscapedPath() {
		case "/.well-known/agent-marketplace.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("market-id", peer.URL))
		default:
			if revision, ok := revisions[req.URL.EscapedPath()]; ok {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(revision)
				return
			}
			if archive, ok := archives[req.URL.EscapedPath()]; ok {
				_, _ = w.Write(archive)
				return
			}
			http.NotFound(w, req)
		}
	}))
	defer peer.Close()

	entry.URL = peer.URL
	entry.Resources = entry.Resources[:1]
	for _, pkg := range packages {
		pkg.Entry.URL = peer.URL
		entry.Resources = append(entry.Resources, pkg.Pin)
	}
	fixture.config.Marketplaces = []config.MarketplaceEntry{entry}
	fixture.resolver = &marketplace.Resolver{HTTPClient: peer.Client()}
	if err := targetprofile.RecordApproval(binding); err != nil {
		t.Fatal(err)
	}
	reader := func(_ context.Context, selected targetprofile.Identity, _ resolver.MarketplaceResolveMode) ([]byte, error) {
		if selected != identity {
			t.Fatalf("profile reader identity = %#v, want %#v", selected, identity)
		}
		return append([]byte(nil), raw...), nil
	}
	result, err := SyncPlaceUpserts(
		context.Background(), fixture.config, []string{identity.TargetID}, environment,
		reader, fixture.resolver, resolver.MarketplaceResolveModeRefresh,
	)
	if err != nil {
		t.Fatalf("SyncPlaceUpserts() error = %v", err)
	}
	if len(result.Committed) != 1 {
		t.Fatalf("SyncPlaceUpserts() committed = %v, want one target", result.Committed)
	}
	var repeated PlaceSyncResult
	if conflictingAggregate {
		repeated, err = SyncPlaceUpserts(
			context.Background(), fixture.config, []string{identity.TargetID}, environment,
			reader, fixture.resolver, resolver.MarketplaceResolveModeRefresh,
		)
		if err != nil {
			t.Fatalf("repeated SyncPlaceUpserts() error = %v", err)
		}
	}
	return result, repeated
}
