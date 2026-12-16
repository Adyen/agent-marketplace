package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/inspection"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

type hostedPlaceFixture struct {
	files                                          []targetprofile.PackageFile
	binding                                        *targetprofile.Binding
	packageDigest, archiveDigest, assessmentDigest string
	server                                         *httptest.Server
	requests                                       *hostedLifecycleRequestCounters
}

func newHostedPlaceFixture(t *testing.T, fixture targetApprovalFixture) *hostedPlaceFixture {
	t.Helper()
	return newHostedPlaceFixtureWithFiles(t, fixture, []targetprofile.PackageFile{{
		SourcePath: "payload/guide.md", DestinationPath: "mods/sample/guide.md",
		Mode: 0o644, Bytes: []byte("owned place package\n"),
	}})
}

func newHostedPlaceFixtureWithFiles(
	t *testing.T,
	fixture targetApprovalFixture,
	files []targetprofile.PackageFile,
) *hostedPlaceFixture {
	t.Helper()
	artifact, err := hccartifact.NewPlaceArtifact("invented-app/mod", "sample", fixture.identity, files)
	if err != nil {
		t.Fatalf("build scoped package artifact: %v", err)
	}
	_, placeholder, archiveDigest, err := hccartifact.EncodeArchives(artifact)
	if err != nil {
		t.Fatalf("encode scoped package archive: %v", err)
	}
	binding := artifact.Manifest.HostPackageIdentity
	if binding == nil {
		t.Fatal("scoped package artifact has no host package identity")
	}

	profileCoordinate := store.ResourceCoordinate{
		Marketplace: "market-id", Registry: "tools-id", Kind: "adapter", Name: fixture.identity.TargetID,
	}
	profileProjection, err := inspection.BuildTargetProfile(
		profileCoordinate, fixture.identity, fixture.profileBytes, 1,
		targetprofile.MaxProfileBytes, targetprofile.MaxProfileBytes,
	)
	if err != nil {
		t.Fatalf("project target profile inspection: %v", err)
	}
	profileRevision := hostedLifecycleRevision(
		t,
		store.ResourceRevision{
			Coordinate: profileCoordinate, ContentDigest: store.RevisionDigest(fixture.identity.RevisionDigest),
		},
		nil,
		inspection.Digest(profileProjection.Payload),
	)
	packageCoordinate := store.ResourceCoordinate{
		Marketplace: "market-id", Registry: "tools-id", Kind: "invented-app/mod", Name: "sample",
	}
	packageDigest := artifact.Manifest.ContentDigest
	packageRevision := hostedLifecycleRevision(
		t,
		store.ResourceRevision{
			Coordinate:    packageCoordinate,
			ContentDigest: store.RevisionDigest(packageDigest),
			ArchiveDigest: store.ArchiveDigest(archiveDigest),
		},
		binding,
		inspection.Digest(placeholder),
	)

	profileRevisionPath := "/api/v1/resources/tools-id/adapter/" + fixture.identity.TargetID +
		"/revisions/" + fixture.identity.RevisionDigest
	profileInspectionPath := profileRevisionPath + "/inspection"
	profileContentPath := profileInspectionPath + "/content"
	packageRevisionPath := "/api/v1/resources/tools-id/" + url.PathEscape("invented-app/mod") +
		"/sample/revisions/" + packageDigest
	packageLatestPath := "/api/v1/resources/tools-id/" + url.PathEscape("invented-app/mod") + "/sample"
	archivePath := "/api/v1/archives/sha256/" + strings.TrimPrefix(archiveDigest, "sha256:")
	requests := &hostedLifecycleRequestCounters{}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/.well-known/agent-marketplace.json":
			requests.wellKnown.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("market-id", server.URL))
		case "/api/v1/registries/tools":
			requests.registries.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mpapi.RegistryDTO{
				ID: "tools-id", Slug: "tools", Origins: []string{"https://git.example.com/tools"},
				Ref: "main", Roots: []store.RegistryRoot{{Path: "adapters"}},
				Acquisition: store.AcquisitionMirror, Listed: true,
			})
		case "/api/v1/search":
			requests.search.Add(1)
			assertHostedProfileFeature(t, r)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []mpapi.ResourceListItem{{
					RegistryID: "tools-id", RegistrySlug: "tools", Kind: "invented-app/mod",
					Name: "sample", Revision: packageDigest, ContentDigest: packageDigest,
					Availability: mpapi.AvailabilityAvailable,
				}},
				"total": 1, "offset": 0, "limit": 100,
			})
		case profileRevisionPath:
			requests.profileRevision.Add(1)
			assertHostedProfileFeature(t, r)
			writeHostedLifecycleRevision(w, profileRevision)
		case profileInspectionPath:
			requests.profileInspection.Add(1)
			assertHostedProfileFeature(t, r)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(profileProjection.Payload)
		case profileContentPath:
			requests.profileContent.Add(1)
			assertHostedProfileFeature(t, r)
			w.Header().Set("Content-Type", inspection.MediaYAML)
			_, _ = w.Write(fixture.profileBytes)
		case packageRevisionPath, packageLatestPath:
			requests.packageRevision.Add(1)
			assertHostedProfileFeature(t, r)
			writeHostedLifecycleRevision(w, packageRevision)
		case archivePath:
			requests.archive.Add(1)
			_, _ = w.Write(placeholder)
		default:
			if strings.HasPrefix(r.URL.EscapedPath(), "/api/v1/archives/") {
				requests.archive.Add(1)
			} else {
				requests.recordUnexpected(r.URL.EscapedPath())
			}
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return &hostedPlaceFixture{
		files: files, binding: binding, packageDigest: packageDigest,
		archiveDigest: archiveDigest, assessmentDigest: string(packageRevision.Assessment.AssessmentDigest),
		server: server, requests: requests,
	}
}

// spec: target-profile-place/assessment-binds-the-exact-profile-online-and-offline
// spec: target-profile-place/changed-xdg-state-root-reports-ownership-unavailable
// spec: target-profile-place/direct-selection-of-a-disabled-target-refuses-without-writes
// spec: target-profile-place/a-mismatched-state-root-produces-no-receipt
// spec: target-profile-place/adapter-only-configuration-syncs-without-coding-agent-harnesses
func TestHostedTargetProfileBootstrapApprovalAndOfflineSync(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	fixture := newTargetApprovalFixture(t)
	hosted := newHostedPlaceFixture(t, fixture)
	files := hosted.files
	binding := hosted.binding
	packageDigest := hosted.packageDigest
	archiveDigest := hosted.archiveDigest
	requests := hosted.requests
	server := hosted.server

	userConfig := fmt.Sprintf(`apiVersion: agent-marketplace/v4
targets: [invented-app]
sources:
  hosted: {marketplace: %s}
resources:
  hosted:
    include:
      - tools/adapter/invented-app: {revision: %s}
      - tools/invented-app.mod/sample: {revision: %s}
`, server.URL, fixture.identity.RevisionDigest, packageDigest)
	if err := os.WriteFile(fixture.userConfig, []byte(userConfig), 0o600); err != nil {
		t.Fatalf("write hosted-only v4 config: %v", err)
	}
	if err := os.Remove(fixture.userLock); err != nil {
		t.Fatalf("remove fixture's initial user lock: %v", err)
	}

	targetPath := filepath.Join(fixture.targetRoot, "mods", "sample", "guide.md")
	output, err := executeCommand("sync")
	if err != nil {
		t.Fatalf("first sync/bootstrap: %v\n%s", err, output)
	}
	if !strings.Contains(output, "target.approval.required") || strings.Contains(output, "different canonical state root") {
		t.Fatalf("first sync output = %q, want pending approval warning", output)
	}
	assertHostedLifecycleLock(t, fixture, server.URL, fixture.identity, *binding, packageDigest, archiveDigest, hosted.assessmentDigest)
	if data, err := os.ReadFile(filepath.Join(fixture.targetRoot, "keep.txt")); err != nil || !bytes.Equal(data, fixture.rootBytes) {
		t.Fatalf("target root sentinel after bootstrap = %q, %v", data, err)
	}
	if _, err := os.Lstat(targetPath); !os.IsNotExist(err) {
		t.Fatalf("unapproved package target stat = %v, want not-exist", err)
	}
	bootstrapRequests := requests.snapshot()
	if bootstrapRequests.profileRevision != 1 || bootstrapRequests.profileInspection != 1 ||
		bootstrapRequests.profileContent != 1 || bootstrapRequests.packageRevision != 1 ||
		bootstrapRequests.archive != 0 || bootstrapRequests.unknown != 0 ||
		bootstrapRequests.wellKnown == 0 || bootstrapRequests.registries == 0 {
		t.Fatalf("bootstrap Marketplace requests = %+v; want exact profile/scoped evidence, no archive or unknown route", bootstrapRequests)
	}
	if paths := requests.unexpectedPaths(); len(paths) > 0 {
		t.Fatalf("unexpected Marketplace paths during bootstrap: %v", paths)
	}
	if receipts, err := filepath.Glob(filepath.Join(fixture.stateRoot, "target-approval-*.json")); err != nil || len(receipts) != 0 {
		t.Fatalf("pre-approval receipts = %v, %v; want none", receipts, err)
	}
	assertHostedDirectInstallRefusals(t, fixture, server.URL, requests)
	assertHostedOrganizationPreapprovalMismatch(t, fixture, requests)
	t.Run("uncached exact grant cannot complete check", func(t *testing.T) {
		binding, err := pipeline.PrepareDeployedPlaceApproval(context.Background(), mustTargetWorkspace(t, fixture), fixture.identity.TargetID)
		if err != nil {
			t.Fatal(err)
		}
		writeHostedOrganizationPreapproval(t, fixture, binding, binding.CanonicalStateRoot)
		stateBefore := snapshotTargetStateTree(t, fixture.stateRoot)
		output, err := executeCommand("sync", "--check")
		if err == nil || !strings.Contains(output+err.Error(), "marketplace.cache.place-metadata-missing") || requests.archive.Load() != 0 {
			t.Fatalf("cold check = %v, archive requests = %d\n%s", err, requests.archive.Load(), output)
		}
		assertTargetStateTreeUnchanged(t, stateBefore, fixture.stateRoot)
	})

	_, stderr, err := executeTargetApprovalAtTerminal(t, "yes\n", nil, "adapter", "trust", fixture.identity.TargetID)
	if err != nil {
		t.Fatalf("approve hosted target: %v\n%s", err, stderr)
	}
	receipts, err := filepath.Glob(filepath.Join(fixture.stateRoot, "target-approval-*.json"))
	if err != nil || len(receipts) != 1 {
		t.Fatalf("approval receipts = %v, %v; want one", receipts, err)
	}
	approvalBinding, err := pipeline.PrepareDeployedPlaceApproval(context.Background(), mustTargetWorkspace(t, fixture), fixture.identity.TargetID)
	if err != nil {
		t.Fatalf("prepare deployed approval binding: %v", err)
	}
	if err := targetprofile.RequireApproval(approvalBinding); err != nil {
		t.Fatalf("require newly recorded approval: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(fixture.targetRoot, "keep.txt")); err != nil || !bytes.Equal(data, fixture.rootBytes) {
		t.Fatalf("target root sentinel after approval = %q, %v", data, err)
	}
	if _, err := os.Lstat(targetPath); !os.IsNotExist(err) {
		t.Fatalf("approval wrote target package = %v, want not-exist", err)
	}
	if got := requests.archive.Load(); got != 0 {
		t.Fatalf("archive requests after approval = %d, want 0", got)
	}

	beforeApprovedArchives := requests.archive.Load()
	t.Run("valid receipt takes precedence over near-match", func(t *testing.T) {
		writeHostedOrganizationPreapproval(t, fixture, approvalBinding, approvalBinding.CanonicalStateRoot+"-other")
		output, err := executeCommand("sync")
		if err != nil || strings.Contains(output, "target.approval.required") {
			t.Fatalf("approved online sync: %v\n%s", err, output)
		}
	})
	if got := requests.archive.Load() - beforeApprovedArchives; got != 1 {
		t.Fatalf("approved sync archive requests = %d, want exactly 1", got)
	}
	if snapshot := requests.snapshot(); snapshot.unknown != 0 {
		t.Fatalf("unexpected Marketplace routes during approved sync: %v", requests.unexpectedPaths())
	}
	approvalBinding, err = pipeline.PrepareDeployedPlaceApproval(context.Background(), mustTargetWorkspace(t, fixture), fixture.identity.TargetID)
	if err != nil {
		t.Fatalf("read deployed profile after install: %v", err)
	}
	assertOwnedTargetPackage(t, fixture, approvalBinding, files[0].Bytes)

	targetTree := snapshotTargetStateTree(t, fixture.targetRoot)
	stateTree := snapshotTargetStateTree(t, fixture.stateRoot)
	onlineConfig, err := os.ReadFile(fixture.userConfig)
	if err != nil {
		t.Fatal(err)
	}
	onlineLock, err := os.ReadFile(fixture.userLock)
	if err != nil {
		t.Fatal(err)
	}
	onlineRequests := requests.snapshot()
	if onlineRequests.unknown != 0 {
		t.Fatalf("unexpected Marketplace routes after online sync: %v", requests.unexpectedPaths())
	}
	assertHostedSyncRefusesProfileMismatch(t, fixture, onlineConfig, onlineLock, requests)
	assertTargetStateTreeUnchanged(t, targetTree, fixture.targetRoot)
	assertTargetStateTreeUnchanged(t, stateTree, fixture.stateRoot)
	if got, err := os.ReadFile(fixture.userConfig); err != nil || !bytes.Equal(got, onlineConfig) {
		t.Fatalf("user config not restored after mismatch checks: %v", err)
	}
	if got, err := os.ReadFile(fixture.userLock); err != nil || !bytes.Equal(got, onlineLock) {
		t.Fatalf("deployed lock not restored after mismatch checks: %v", err)
	}
	offlineConfig := snapshotTargetStateTree(t, fixture.userConfig)
	offlineLock := snapshotTargetStateTree(t, fixture.userLock)
	onlineRequests = requests.snapshot()

	server.Close()
	output, err = executeCommand("sync", "--offline")
	if err != nil {
		t.Fatalf("offline sync after Marketplace shutdown: %v\n%s", err, output)
	}
	assertTargetStateTreeUnchanged(t, targetTree, fixture.targetRoot)
	assertTargetStateTreeUnchanged(t, stateTree, fixture.stateRoot)
	assertTargetStateTreeUnchanged(t, offlineConfig, fixture.userConfig)
	assertTargetStateTreeUnchanged(t, offlineLock, fixture.userLock)
	if offlineRequests := requests.snapshot(); offlineRequests != onlineRequests {
		t.Fatalf("offline sync changed Marketplace counters: before=%+v after=%+v", onlineRequests, offlineRequests)
	}
	assertHostedOrganizationPreapprovalCreatesReceipt(t, fixture, requests, files[0].Bytes)
	assertHostedInstallationUnavailableAtChangedStateRoot(
		t, fixture, pipeline.PlaceInstallationID(approvalBinding),
	)
}

func writeHostedOrganizationPreapproval(
	t *testing.T,
	fixture targetApprovalFixture,
	binding targetprofile.ApprovalBinding,
	canonicalStateRoots ...string,
) string {
	t.Helper()
	if len(binding.CommandRoles) != 0 || binding.Executable != (targetprofile.ExecutableBinding{}) {
		t.Fatalf("hosted fixture unexpectedly authorizes execution: roles=%v executable=%+v", binding.CommandRoles, binding.Executable)
	}
	path := filepath.Join(fixture.home, "organization.yaml")
	var data strings.Builder
	data.WriteString("apiVersion: agent-marketplace/v4\nadapter_pretrusts:\n")
	for _, canonicalStateRoot := range canonicalStateRoots {
		fmt.Fprintf(&data, `  - os: %q
    adapter_id: %q
    adapter_digest: %q
    canonical_root: %q
    canonical_state_root: %q
    executable: no-execution
    command_roles: []
`, binding.OS, binding.Profile.TargetID, binding.Profile.RevisionDigest, binding.CanonicalRoot, canonicalStateRoot)
	}
	if err := os.WriteFile(path, []byte(data.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	config.SetTestOrganizationConfigPath(t, path)
	return path
}

func assertHostedOrganizationPreapprovalMismatch(
	t *testing.T,
	fixture targetApprovalFixture,
	requests *hostedLifecycleRequestCounters,
) {
	t.Helper()
	t.Run("organization preapproval state-root mismatch", func(t *testing.T) {
		binding, err := pipeline.PrepareDeployedPlaceApproval(
			context.Background(), mustTargetWorkspace(t, fixture), fixture.identity.TargetID,
		)
		if err != nil {
			t.Fatalf("prepare deployed binding for preapproval: %v", err)
		}
		otherStateRoot := filepath.Join(filepath.Dir(fixture.stateRoot), "other-agent-marketplace")
		if err := os.MkdirAll(otherStateRoot, 0o700); err != nil {
			t.Fatalf("create alternate canonical state root: %v", err)
		}
		orgPath := writeHostedOrganizationPreapproval(t, fixture, binding, otherStateRoot)

		targetBefore := snapshotTargetStateTree(t, fixture.targetRoot)
		stateBefore := snapshotTargetStateTree(t, fixture.stateRoot)
		otherStateBefore := snapshotTargetStateTree(t, otherStateRoot)
		configBefore := snapshotTargetStateTree(t, fixture.userConfig)
		lockBefore := snapshotTargetStateTree(t, fixture.userLock)
		orgBefore := snapshotTargetStateTree(t, orgPath)
		archivesBefore := requests.archive.Load()

		checkOutput, checkErr := executeCommand("sync", "--check", "--offline")
		if checkErr != nil || !strings.Contains(checkOutput, "target.approval.required") || strings.Contains(checkOutput, "target.place.out-of-sync") {
			t.Fatalf("check with mismatched grant = %v\n%s; want pending, not drift", checkErr, checkOutput)
		}
		output, err := executeCommand("sync")
		if err != nil || !strings.Contains(output, "target.approval.required") ||
			!strings.Contains(output, "organization preapproval names a different canonical state root") ||
			strings.Contains(output, otherStateRoot) {
			t.Fatalf("sync with mismatched organization preapproval = %v\n%s; want state-root-specific refusal without the policy path", err, output)
		}
		if got := requests.archive.Load(); got != archivesBefore {
			t.Fatalf("mismatched preapproval fetched package archive: before=%d after=%d", archivesBefore, got)
		}
		if receipts, err := filepath.Glob(filepath.Join(fixture.stateRoot, "target-approval-*.json")); err != nil || len(receipts) != 0 {
			t.Fatalf("mismatched preapproval receipts = %v, %v; want none", receipts, err)
		}
		if receipts, err := filepath.Glob(filepath.Join(otherStateRoot, "target-approval-*.json")); err != nil || len(receipts) != 0 {
			t.Fatalf("alternate state-root receipts = %v, %v; want none", receipts, err)
		}
		assertTargetStateTreeUnchanged(t, targetBefore, fixture.targetRoot)
		assertTargetStateTreeUnchanged(t, stateBefore, fixture.stateRoot)
		assertTargetStateTreeUnchanged(t, otherStateBefore, otherStateRoot)
		assertTargetStateTreeUnchanged(t, configBefore, fixture.userConfig)
		assertTargetStateTreeUnchanged(t, lockBefore, fixture.userLock)
		assertTargetStateTreeUnchanged(t, orgBefore, orgPath)
	})
}

func assertHostedOrganizationPreapprovalCreatesReceipt(
	t *testing.T,
	fixture targetApprovalFixture,
	requests *hostedLifecycleRequestCounters,
	wantFile []byte,
) {
	t.Helper()
	t.Run("exact organization preapproval", func(t *testing.T) {
		binding, err := pipeline.PrepareDeployedPlaceApproval(
			context.Background(), mustTargetWorkspace(t, fixture), fixture.identity.TargetID,
		)
		if err != nil {
			t.Fatalf("prepare deployed binding for preapproval: %v", err)
		}
		orgPath := writeHostedOrganizationPreapproval(t, fixture, binding, binding.CanonicalStateRoot+"-other", binding.CanonicalStateRoot)
		receipts, err := filepath.Glob(filepath.Join(fixture.stateRoot, "target-approval-*.json"))
		if err != nil || len(receipts) != 1 {
			t.Fatalf("interactive approval receipts = %v, %v; want one fixture-owned receipt", receipts, err)
		}
		if err := os.WriteFile(receipts[0], []byte("invalid receipt"), 0o600); err != nil {
			t.Fatal(err)
		}
		output, err := executeCommand("sync", "--check", "--offline")
		if err == nil || !strings.Contains(output+err.Error(), "target.approval.receipt-invalid") {
			t.Fatalf("check with invalid receipt and exact grant = %v\n%s", err, output)
		}
		// Keep the verified cache, but remove the fixture installation and consent.
		ownershipPath := filepath.Join(
			fixture.stateRoot, "ownership", ownership.RootKey(binding.CanonicalRoot), "state.json",
		)
		for _, path := range []string{receipts[0], ownershipPath, filepath.Join(fixture.targetRoot, "mods", "sample", "guide.md")} {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}
		targetBefore := snapshotTargetStateTree(t, fixture.targetRoot)
		stateBeforeCheck := snapshotTargetStateTree(t, fixture.stateRoot)
		configBefore := snapshotTargetStateTree(t, fixture.userConfig)
		lockBefore := snapshotTargetStateTree(t, fixture.userLock)
		orgBefore := snapshotTargetStateTree(t, orgPath)
		requestsBefore := requests.snapshot()

		checkOutput, checkErr := executeCommand("sync", "--check", "--offline")
		if checkErr == nil || !strings.Contains(checkOutput+checkErr.Error(), "target.place.out-of-sync") || strings.Contains(checkOutput, "target.approval.required") {
			t.Fatalf("offline check with exact grant = %v\n%s; want place drift", checkErr, checkOutput)
		}
		if receipts, err := filepath.Glob(filepath.Join(fixture.stateRoot, "target-approval-*.json")); err != nil || len(receipts) != 0 {
			t.Fatalf("check created organization approval receipt: %v, %v; output=%s err=%v", receipts, err, checkOutput, checkErr)
		}
		assertTargetStateTreeUnchanged(t, targetBefore, fixture.targetRoot)
		assertTargetStateTreeUnchanged(t, stateBeforeCheck, fixture.stateRoot)
		assertTargetStateTreeUnchanged(t, configBefore, fixture.userConfig)
		assertTargetStateTreeUnchanged(t, lockBefore, fixture.userLock)
		assertTargetStateTreeUnchanged(t, orgBefore, orgPath)

		output, err = executeCommand("sync", "--offline")
		if err != nil {
			t.Fatalf("offline sync with exact organization preapproval: %v\n%s", err, output)
		}
		receipts, err = filepath.Glob(filepath.Join(fixture.stateRoot, "target-approval-*.json"))
		if err != nil || len(receipts) != 1 {
			t.Fatalf("organization approval receipts = %v, %v; want one", receipts, err)
		}
		receiptBytes, err := os.ReadFile(receipts[0])
		if err != nil {
			t.Fatalf("read organization approval receipt: %v", err)
		}
		var receipt map[string]any
		if err := json.Unmarshal(receiptBytes, &receipt); err != nil || receipt["authority"] != "organization" {
			t.Fatalf("organization approval receipt authority = %v, %v; want organization", receipt, err)
		}
		if err := targetprofile.RequireApproval(binding); err != nil {
			t.Fatalf("recorded organization approval is not usable: %v", err)
		}
		if after := requests.snapshot(); after != requestsBefore {
			t.Fatalf("offline organization preapproval sync changed Marketplace requests: before=%+v after=%+v", requestsBefore, after)
		}
		assertOwnedTargetPackage(t, fixture, binding, wantFile)
		assertTargetStateTreeUnchanged(t, configBefore, fixture.userConfig)
		assertTargetStateTreeUnchanged(t, lockBefore, fixture.userLock)
		assertTargetStateTreeUnchanged(t, orgBefore, orgPath)
	})
}

func assertHostedDirectInstallRefusals(
	t *testing.T,
	fixture targetApprovalFixture,
	endpoint string,
	requests *hostedLifecycleRequestCounters,
) {
	t.Helper()
	originalConfig, err := os.ReadFile(fixture.userConfig)
	if err != nil {
		t.Fatal(err)
	}
	targetBefore := snapshotTargetStateTree(t, fixture.targetRoot)
	stateBefore := snapshotTargetStateTree(t, fixture.stateRoot)
	lockBefore := snapshotTargetStateTree(t, fixture.userLock)
	enabledConfig := bytes.Replace(
		originalConfig, []byte("targets: [invented-app]"), []byte("targets: [factory, invented-app]"), 1,
	)
	disabledConfig := bytes.Replace(
		originalConfig, []byte("targets: [invented-app]"), []byte("targets: [factory]"), 1,
	)
	if bytes.Equal(enabledConfig, originalConfig) || bytes.Equal(disabledConfig, originalConfig) {
		t.Fatal("hosted authored config did not contain the expected invented-app target selection")
	}
	policyConfig := append(append([]byte(nil), enabledConfig...), []byte("allowed_marketplaces: []\n")...)
	missingTarget := filepath.Join(fixture.home, "missing-target")
	for _, test := range []struct {
		name     string
		config   []byte
		override string
		want     string
	}{
		{name: "unapproved", config: enabledConfig, want: "target.approval.required"},
		{name: "disabled", config: disabledConfig, want: "target.place.disabled"},
		{name: "unavailable", config: enabledConfig, override: missingTarget, want: "target.place.unavailable"},
		{name: "policy blocked", config: policyConfig, want: "marketplace.profile.selection-invalid"},
	} {
		if !t.Run(test.name, func(t *testing.T) {
			defer func() {
				if err := os.WriteFile(fixture.userConfig, originalConfig, 0o600); err != nil {
					t.Errorf("restore hosted authored config: %v", err)
				}
			}()
			if err := os.WriteFile(fixture.userConfig, test.config, 0o600); err != nil {
				t.Fatal(err)
			}
			if test.override != "" {
				if _, err := os.Lstat(test.override); !os.IsNotExist(err) {
					t.Fatalf("unavailable test root already exists: %v", err)
				}
				t.Setenv("INVENTED_APP_HOME", test.override)
			}
			configBefore := snapshotTargetStateTree(t, fixture.userConfig)
			requestsBefore := requests.snapshot()
			output, err := executeCommand(
				"install", "--scope", "user", endpoint+"/r/tools/invented-app.mod/sample",
			)
			if after := requests.snapshot(); after != requestsBefore {
				t.Fatalf("direct install made Marketplace requests: before=%+v after=%+v output=%s err=%v", requestsBefore, after, output, err)
			}
			assertTargetStateTreeUnchanged(t, targetBefore, fixture.targetRoot)
			assertTargetStateTreeUnchanged(t, stateBefore, fixture.stateRoot)
			assertTargetStateTreeUnchanged(t, lockBefore, fixture.userLock)
			assertTargetStateTreeUnchanged(t, configBefore, fixture.userConfig)
			if test.override != "" {
				if _, err := os.Lstat(test.override); !os.IsNotExist(err) {
					t.Fatalf("direct install created unavailable target root: %v", err)
				}
			}
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("direct install refusal = %v\n%s; want %q", err, output, test.want)
			}
			if test.name == "policy blocked" && !strings.Contains(err.Error(), "allowed_marketplaces") {
				t.Fatalf("policy refusal did not name allowed_marketplaces: %v", err)
			}
		}) {
			t.FailNow()
		}
	}
}

func assertHostedInstallationUnavailableAtChangedStateRoot(
	t *testing.T,
	fixture targetApprovalFixture,
	installationID string,
) {
	t.Helper()
	targetBefore := snapshotTargetStateTree(t, fixture.targetRoot)
	stateBefore := snapshotTargetStateTree(t, fixture.stateRoot)
	configBefore := snapshotTargetStateTree(t, fixture.userConfig)
	lockBefore := snapshotTargetStateTree(t, fixture.userLock)

	newStateHome := filepath.Join(fixture.home, "alternate-state")
	newStateRoot := filepath.Join(newStateHome, "agent-marketplace")
	if err := os.MkdirAll(newStateRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", newStateHome)
	newStateBefore := snapshotTargetStateTree(t, newStateRoot)
	assertUnchanged := func() {
		t.Helper()
		assertTargetStateTreeUnchanged(t, targetBefore, fixture.targetRoot)
		assertTargetStateTreeUnchanged(t, stateBefore, fixture.stateRoot)
		assertTargetStateTreeUnchanged(t, configBefore, fixture.userConfig)
		assertTargetStateTreeUnchanged(t, lockBefore, fixture.userLock)
		assertTargetStateTreeUnchanged(t, newStateBefore, newStateRoot)
	}

	statusOutput, err := executeCommand("status")
	if err != nil || !strings.Contains(statusOutput, "target.place.ownership-unavailable") {
		t.Fatalf("status with changed state root = %v\n%s; want target.place.ownership-unavailable", err, statusOutput)
	}
	if rows := statusSection(statusOutput, "ADAPTER RESOURCES"); strings.Contains(rows, "invented-app.mod/sample") {
		t.Fatalf("status claimed the old package at the changed state root:\n%s", rows)
	}
	assertUnchanged()

	syncOutput, err := executeCommand("sync", "--offline")
	syncDiagnostics := syncOutput
	if err != nil {
		syncDiagnostics += "\n" + err.Error()
	}
	if !strings.Contains(syncDiagnostics, "target.approval.required") &&
		!strings.Contains(syncDiagnostics, "target.place.ownership-unavailable") {
		t.Fatalf("offline sync with changed state root = %v\n%s; want approval or ownership-unavailable diagnostic", err, syncOutput)
	}
	assertUnchanged()

	stdout, stderr, err := executeTargetApprovalAtTerminal(
		t, "yes\n", nil, "adapter", "retire", installationID,
	)
	retireDiagnostics := stdout + stderr
	if err != nil {
		retireDiagnostics += "\n" + err.Error()
	}
	if err == nil || !strings.Contains(err.Error(), "ownership.place-installation-not-found") {
		t.Fatalf("retire with changed state root = %v\n%s; want ownership.place-installation-not-found", err, retireDiagnostics)
	}
	if strings.Contains(retireDiagnostics, "Type yes to retire:") {
		t.Fatalf("retire prompted before rejecting unavailable installation:\n%s", retireDiagnostics)
	}
	assertUnchanged()
}

func assertHostedSyncRefusesProfileMismatch(
	t *testing.T,
	fixture targetApprovalFixture,
	onlineConfig, onlineLock []byte,
	requests *hostedLifecycleRequestCounters,
) {
	t.Helper()
	alternateBytes := bytes.Replace(fixture.profileBytes, []byte("label: Invented App"), []byte("label: Altered App"), 1)
	if bytes.Equal(alternateBytes, fixture.profileBytes) {
		t.Fatal("could not alter target-profile fixture label")
	}
	alternate := fixture.identity
	alternate.RevisionDigest = inspection.Digest(alternateBytes)
	if err := alternate.Validate(); err != nil {
		t.Fatalf("validate alternate profile identity: %v", err)
	}
	if _, err := targetprofile.Parse(alternateBytes, alternate); err != nil {
		t.Fatalf("parse alternate profile: %v", err)
	}

	document, err := lockfile.Decode(onlineLock)
	if err != nil {
		t.Fatalf("decode online lock for profile mismatch: %v", err)
	}
	if len(document.Marketplaces) != 1 {
		t.Fatalf("online lock has %d Marketplace endpoints, want one", len(document.Marketplaces))
	}
	if _, ok := marketplaceLockResource(document, "sample"); !ok {
		t.Fatal("online lock lacks the scoped sample package")
	}
	var profileRecord *lockfile.MarketplaceResourceLock
	for i := range document.Marketplaces[0].Resources {
		record := &document.Marketplaces[0].Resources[i]
		if record.Kind == "adapter" && record.Name == fixture.identity.TargetID {
			profileRecord = record
			break
		}
	}
	if profileRecord == nil {
		t.Fatalf("online lock lacks selected profile: %+v", document.Marketplaces[0].Resources)
	}
	profileRecord.Revision = alternate.RevisionDigest
	profileRecord.ContentDigest = lockfile.Digest(alternate.RevisionDigest)
	profileRecord.ProfileIdentity = &alternate
	alteredLock, err := lockfile.Encode(document)
	if err != nil {
		t.Fatalf("encode mismatched hosted profile lock: %v", err)
	}

	if count := bytes.Count(onlineConfig, []byte(fixture.identity.RevisionDigest)); count != 1 {
		t.Fatalf("authored profile revision appears %d times in user config, want one", count)
	}
	alteredConfig := bytes.Replace(onlineConfig, []byte(fixture.identity.RevisionDigest), []byte(alternate.RevisionDigest), 1)
	if bytes.Contains(alteredConfig, []byte(fixture.identity.RevisionDigest)) ||
		bytes.Count(alteredConfig, []byte(alternate.RevisionDigest)) != 1 {
		t.Fatal("failed to replace only the authored profile revision pin")
	}

	configBefore := snapshotTargetStateTree(t, fixture.userConfig)
	lockBefore := snapshotTargetStateTree(t, fixture.userLock)
	if !bytes.Equal(configBefore["."].bytes, onlineConfig) || !bytes.Equal(lockBefore["."].bytes, onlineLock) {
		t.Fatal("online config or lock changed before mismatch check")
	}
	defer func() {
		if err := os.WriteFile(fixture.userConfig, onlineConfig, configBefore["."].mode.Perm()); err != nil {
			t.Errorf("restore online config after mismatch check: %v", err)
		}
		if err := os.WriteFile(fixture.userLock, onlineLock, lockBefore["."].mode.Perm()); err != nil {
			t.Errorf("restore online lock after mismatch check: %v", err)
		}
	}()
	if err := os.WriteFile(fixture.userConfig, alteredConfig, configBefore["."].mode.Perm()); err != nil {
		t.Fatalf("stage mismatched profile config: %v", err)
	}
	if err := os.WriteFile(fixture.userLock, alteredLock, lockBefore["."].mode.Perm()); err != nil {
		t.Fatalf("stage mismatched profile lock: %v", err)
	}

	stagedConfig := snapshotTargetStateTree(t, fixture.userConfig)
	stagedLock := snapshotTargetStateTree(t, fixture.userLock)
	if !bytes.Equal(stagedConfig["."].bytes, alteredConfig) || !bytes.Equal(stagedLock["."].bytes, alteredLock) {
		t.Fatal("mismatched config or lock candidate was not staged exactly")
	}
	targetTree := snapshotTargetStateTree(t, fixture.targetRoot)
	stateTree := snapshotTargetStateTree(t, fixture.stateRoot)
	requestSnapshot := requests.snapshot()
	for _, args := range [][]string{{"sync"}, {"sync", "--offline"}} {
		output, commandErr := executeCommand(args...)
		message := output
		if commandErr != nil {
			message += commandErr.Error()
		}
		if commandErr == nil || !strings.Contains(message, "marketplace.profile.revision-mismatch") ||
			!strings.Contains(message, "sample") || !strings.Contains(message, "invented-app") {
			t.Fatalf("%v with mismatched profile candidate error = %v\n%s", args, commandErr, output)
		}
		if current := requests.snapshot(); current != requestSnapshot {
			t.Fatalf("%v with mismatched profile made Marketplace requests: before=%+v after=%+v", args, requestSnapshot, current)
		}
		assertTargetStateTreeUnchanged(t, targetTree, fixture.targetRoot)
		assertTargetStateTreeUnchanged(t, stateTree, fixture.stateRoot)
		assertTargetStateTreeUnchanged(t, stagedConfig, fixture.userConfig)
		assertTargetStateTreeUnchanged(t, stagedLock, fixture.userLock)
	}
}

type hostedLifecycleRequestCounters struct {
	wellKnown         atomic.Int32
	registries        atomic.Int32
	profileRevision   atomic.Int32
	profileInspection atomic.Int32
	profileContent    atomic.Int32
	packageRevision   atomic.Int32
	archive           atomic.Int32
	search            atomic.Int32
	unknown           atomic.Int32
	unknownMu         sync.Mutex
	unknownPaths      []string
}

type hostedLifecycleRequestSnapshot struct {
	wellKnown         int32
	registries        int32
	profileRevision   int32
	profileInspection int32
	profileContent    int32
	packageRevision   int32
	archive           int32
	search            int32
	unknown           int32
}

func (c *hostedLifecycleRequestCounters) snapshot() hostedLifecycleRequestSnapshot {
	return hostedLifecycleRequestSnapshot{
		wellKnown: c.wellKnown.Load(), registries: c.registries.Load(),
		profileRevision: c.profileRevision.Load(), profileInspection: c.profileInspection.Load(),
		profileContent: c.profileContent.Load(), packageRevision: c.packageRevision.Load(),
		archive: c.archive.Load(), search: c.search.Load(), unknown: c.unknown.Load(),
	}
}

func (c *hostedLifecycleRequestCounters) recordUnexpected(path string) {
	c.unknown.Add(1)
	c.unknownMu.Lock()
	c.unknownPaths = append(c.unknownPaths, path)
	c.unknownMu.Unlock()
}

func (c *hostedLifecycleRequestCounters) unexpectedPaths() []string {
	c.unknownMu.Lock()
	defer c.unknownMu.Unlock()
	return append([]string(nil), c.unknownPaths...)
}

func hostedLifecycleRevision(
	t *testing.T,
	revision store.ResourceRevision,
	binding *targetprofile.Binding,
	inspectionDigest string,
) store.AssessedResourceRevision {
	t.Helper()
	if strings.Contains(revision.Coordinate.Kind, "/") && revision.Requires == "" {
		revision.Requires = "[]"
	}
	assessment, err := store.FinalizeResourceAssessment(store.ResourceAssessment{
		Coordinate: revision.Coordinate, ContentDigest: revision.ContentDigest,
		AnalyzerVersion: "hosted-lifecycle-fixture", PolicyDigest: store.PolicyDigest("sha256:" + strings.Repeat("a", 64)),
		Decision:                 store.AssessmentDecisionAllow,
		InspectionManifestDigest: store.RevisionDigest(inspectionDigest),
		AssessedAt:               time.Unix(1, 0).UTC(), HostPackageIdentity: binding,
	})
	if err != nil {
		t.Fatalf("finalize hosted revision assessment: %v", err)
	}
	return store.AssessedResourceRevision{
		ResourceRevision: revision,
		Assessment:       assessment,
		Occurrence: store.ResourceOccurrence{
			Coordinate: revision.Coordinate, ContentDigest: revision.ContentDigest,
			Commit: strings.Repeat("1", 40), ManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("f", 64)),
		},
	}
}

func writeHostedLifecycleRevision(w http.ResponseWriter, revision store.AssessedResourceRevision) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		store.AssessedResourceRevision
		CurrentAvailability struct {
			Availability string `json:"availability"`
		} `json:"current_availability"`
		Requires json.RawMessage `json:"requires,omitempty"`
	}{
		AssessedResourceRevision: revision,
		CurrentAvailability: struct {
			Availability string `json:"availability"`
		}{Availability: "available"},
		Requires: json.RawMessage(revision.Requires),
	})
}

func assertHostedProfileFeature(t *testing.T, r *http.Request) {
	t.Helper()
	if values := r.Header.Values("X-Agent-Marketplace-Features"); len(values) != 1 ||
		values[0] != mpapi.TargetProfilePlaceFeature {
		t.Errorf("place metadata feature header = %q, want exactly %q", values, mpapi.TargetProfilePlaceFeature)
	}
}

func assertHostedLifecycleLock(
	t *testing.T,
	fixture targetApprovalFixture,
	endpoint string,
	identity targetprofile.Identity,
	binding targetprofile.Binding,
	packageDigest, archiveDigest, assessmentDigest string,
) {
	t.Helper()
	raw, err := os.ReadFile(fixture.userLock)
	if err != nil {
		t.Fatalf("read bootstrapped user lock: %v", err)
	}
	doc, err := lockfile.Decode(raw)
	if err != nil {
		t.Fatalf("decode bootstrapped user lock: %v", err)
	}
	if len(doc.Marketplaces) != 1 {
		t.Fatalf("bootstrapped Marketplace entries = %#v, want one", doc.Marketplaces)
	}
	market := doc.Marketplaces[0]
	if market.URL != endpoint || market.InstanceID != "market-id" ||
		!reflect.DeepEqual(market.RegistryBindings, []lockfile.MarketplaceRegistryBinding{{Name: "tools", RegistryID: "tools-id"}}) ||
		len(market.Resources) != 2 {
		t.Fatalf("bootstrapped Marketplace lock = %+v", market)
	}
	profileWant := lockfile.MarketplaceResourceLock{
		RegistryName: "tools", RegistryID: "tools-id", Kind: "adapter", Name: identity.TargetID,
		Revision: identity.RevisionDigest, ContentDigest: lockfile.Digest(identity.RevisionDigest),
		ProfileIdentity: &identity, Acquisition: lockfile.MarketplaceAcquisitionMirror,
	}
	packageWant := lockfile.MarketplaceResourceLock{
		RegistryName: "tools", RegistryID: "tools-id", Kind: "invented-app/mod", Name: "sample",
		Revision: packageDigest, ContentDigest: lockfile.Digest(packageDigest),
		ArchiveDigest: lockfile.Digest(archiveDigest), AssessmentDigest: lockfile.Digest(assessmentDigest),
		HostPackageIdentity: &binding, Acquisition: lockfile.MarketplaceAcquisitionMirror,
	}
	var profileLock, packageLock *lockfile.MarketplaceResourceLock
	for i := range market.Resources {
		switch market.Resources[i].Kind {
		case "adapter":
			profileLock = &market.Resources[i]
		case "invented-app/mod":
			packageLock = &market.Resources[i]
		}
	}
	if profileLock == nil || !reflect.DeepEqual(*profileLock, profileWant) {
		t.Fatalf("bootstrapped profile lock = %+v, want %+v", profileLock, profileWant)
	}
	if packageLock == nil || !reflect.DeepEqual(*packageLock, packageWant) {
		t.Fatalf("bootstrapped scoped package lock = %+v, want %+v", packageLock, packageWant)
	}
}

// spec: target-profile-place/guided-install-trusts-enables-and-syncs-a-scoped-adapter-resource
// spec: target-profile-place/declining-adapter-trust-leaves-state-unchanged
func TestGuidedMarketplaceAdapterInstall(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	fixture, hosted, minimalConfig := newGuidedMarketplaceInstallFixture(t)
	requests := hosted.requests
	server := hosted.server

	cacheRoot := filepath.Join(fixture.home, ".cache")
	if err := os.MkdirAll(cacheRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	configBefore := snapshotTargetStateTree(t, fixture.userConfig)
	targetBefore := snapshotTargetStateTree(t, fixture.targetRoot)
	stateBefore := snapshotTargetStateTree(t, fixture.stateRoot)
	cacheBefore := snapshotTargetStateTree(t, cacheRoot)
	requestsBefore := requests.snapshot()
	assertUnchanged := func() {
		t.Helper()
		assertTargetStateTreeUnchanged(t, configBefore, fixture.userConfig)
		assertTargetStateTreeUnchanged(t, targetBefore, fixture.targetRoot)
		assertTargetStateTreeUnchanged(t, stateBefore, fixture.stateRoot)
		assertTargetStateTreeUnchanged(t, cacheBefore, cacheRoot)
		if _, err := os.Lstat(fixture.userLock); !os.IsNotExist(err) {
			t.Fatalf("untrusted install created user lock: %v", err)
		}
		if got := requests.archive.Load(); got != 0 {
			t.Fatalf("untrusted install fetched package archive: %d", got)
		}
	}
	assertNoAcquisition := func() {
		t.Helper()
		assertUnchanged()
		if after := requests.snapshot(); after != requestsBefore {
			t.Fatalf("untrusted install made Marketplace requests: before=%+v after=%+v", requestsBefore, after)
		}
	}

	// Non-interactive and --yes/piped input cannot start acquisition for an
	// adapter that is not already deployed and approved.
	for _, args := range [][]string{
		{"install", "--scope", "user", "invented-app.mod/sample"},
		{"install", "--scope", "user", "--yes", "invented-app.mod/sample"},
	} {
		output, err := executeCommandWithInput(context.Background(), strings.NewReader("yes\n"), args...)
		message := output
		if err != nil {
			message += err.Error()
		}
		if err == nil || strings.Contains(message, "Type yes to trust:") {
			t.Fatalf("%v = %v\n%s; want refusal without acquisition", args, err, output)
		}
		assertNoAcquisition()
	}

	// Scope-ineligible and policy-denied requests refuse before acquisition.
	output, err := executeCommand("install", "--scope", "repo", "invented-app.mod/sample")
	if err == nil || !strings.Contains(err.Error(), "marketplace.profile.invalid-scope") {
		t.Fatalf("repo-scope guided install = %v\n%s; want marketplace.profile.invalid-scope", err, output)
	}
	policyConfig := minimalConfig + "allowed_marketplaces: []\n"
	if err := os.WriteFile(fixture.userConfig, []byte(policyConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err = executeCommand("install", "--scope", "user", "invented-app.mod/sample")
	if err == nil || !strings.Contains(err.Error(), "marketplace.profile.selection-invalid") {
		t.Fatalf("policy-denied guided install = %v\n%s; want marketplace.profile.selection-invalid", err, output)
	}
	if err := os.WriteFile(fixture.userConfig, []byte(minimalConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if restored, err := os.ReadFile(fixture.userConfig); err != nil || string(restored) != minimalConfig {
		t.Fatalf("minimal config not restored after policy refusal: %q, %v", restored, err)
	}
	configBefore = snapshotTargetStateTree(t, fixture.userConfig)
	assertNoAcquisition()

	// Declining the trust prompt leaves config, lock, cache, receipts, and
	// installed files unchanged.
	_, _, err = executeTargetApprovalAtTerminal(t, "no\n", func() {
		if got := requests.archive.Load(); got != 0 {
			t.Errorf("package archive requested before confirmation: %d", got)
		}
	}, "install", "--scope", "user", "invented-app.mod/sample")
	if err == nil || !strings.Contains(err.Error(), "target.confirmation-required") {
		t.Fatalf("declined guided install = %v; want target.confirmation-required", err)
	}
	assertUnchanged()

	// Terminal confirmation installs: exact lock records, user-layer
	// enablement without a dummy harness, then a normal sync.
	var promptArmed bool
	stdout, stderr, err := executeTargetApprovalAtTerminal(t, "yes\n", func() {
		promptArmed = true
		if got := requests.archive.Load(); got != 0 {
			t.Errorf("package archive requested before confirmation: %d", got)
		}
	}, "install", "--scope", "user", "--accept-risk", "invented-app.mod/sample")
	if err != nil {
		t.Fatalf("guided install failed: %v\n%s\n%s", err, stdout, stderr)
	}
	if !promptArmed || !strings.Contains(stderr, "Type yes to trust:") {
		t.Fatalf("guided install did not show the trust prompt:\n%s", stderr)
	}
	if !strings.Contains(stderr, fixture.targetRoot) ||
		!strings.Contains(stderr, shortDigest(fixture.identity.RevisionDigest)) {
		t.Fatalf("trust prompt omitted fixture root %q or profile digest %q:\n%s",
			fixture.targetRoot, shortDigest(fixture.identity.RevisionDigest), stderr)
	}
	assertHostedLifecycleLock(t, fixture, server.URL, fixture.identity, *hosted.binding,
		hosted.packageDigest, hosted.archiveDigest, hosted.assessmentDigest)
	configBytes, err := os.ReadFile(fixture.userConfig)
	if err != nil {
		t.Fatal(err)
	}
	v4, err := config.LoadV4ConfigFromPath(fixture.userConfig)
	if err != nil {
		t.Fatalf("parse guided user config: %v\n%s", err, configBytes)
	}
	if !v4.HasHarnesses || !reflect.DeepEqual(v4.Harnesses, []string{"invented-app"}) {
		t.Fatalf("guided config selection = has-list:%v list:%v targets:%v; want exactly [invented-app]:\n%s",
			v4.HasHarnesses, v4.Harnesses, v4.Targets, configBytes)
	}
	if got, err := os.ReadFile(filepath.Join(fixture.targetRoot, "mods", "sample", "guide.md")); err != nil ||
		!bytes.Equal(got, hosted.files[0].Bytes) {
		t.Fatalf("guided installed file = %q, %v", got, err)
	}
	if got := requests.archive.Load(); got != 1 {
		t.Fatalf("guided install archive requests = %d, want exactly 1", got)
	}
	if receipts, err := filepath.Glob(filepath.Join(fixture.stateRoot, "target-approval-*.json")); err != nil || len(receipts) != 1 {
		t.Fatalf("guided install approval receipts = %v, %v; want one", receipts, err)
	}
	if paths := requests.unexpectedPaths(); len(paths) > 0 {
		t.Fatalf("unexpected Marketplace paths during guided install: %v", paths)
	}

	// The explicit browser locator with an explicit revision reaches the
	// already trusted adapter headlessly.
	locator := fmt.Sprintf("%s/r/tools/invented-app.mod/sample/revisions/%s", server.URL, hosted.packageDigest)
	if output, err := executeCommand("install", "--scope", "user", locator); err != nil {
		t.Fatalf("explicit-revision guided install = %v\n%s", err, output)
	}
	if got, err := os.ReadFile(filepath.Join(fixture.targetRoot, "mods", "sample", "guide.md")); err != nil ||
		!bytes.Equal(got, hosted.files[0].Bytes) {
		t.Fatalf("installed file after explicit reinstall = %q, %v", got, err)
	}
}

// spec: target-profile-place/guided-install-trusts-enables-and-syncs-a-scoped-adapter-resource
func TestGuidedMarketplaceAdapterInstallFromUnregisteredEndpoint(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	fixture := newTargetApprovalFixture(t)
	hosted := newHostedPlaceFixture(t, fixture)
	if err := os.Remove(fixture.userConfig); err != nil {
		t.Fatalf("remove fixture user config: %v", err)
	}
	if err := os.Remove(fixture.userLock); err != nil {
		t.Fatalf("remove fixture user lock: %v", err)
	}
	organizationConfig := filepath.Join(fixture.home, "organization.yaml")
	if err := os.WriteFile(organizationConfig, []byte("apiVersion: agent-marketplace/v4\ntargets: [codex]\nsources: {}\n"), 0o600); err != nil {
		t.Fatalf("write organization config: %v", err)
	}
	config.SetTestOrganizationConfigPath(t, organizationConfig)

	repoConfig := config.ProjectConfigPath(fixture.repo)
	if _, err := os.Lstat(repoConfig); !os.IsNotExist(err) {
		t.Fatalf("repository config unexpectedly exists before install: %v", err)
	}
	locator := fmt.Sprintf("%s/r/tools/invented-app.mod/sample", hosted.server.URL)
	stdout, stderr, err := executeTargetApprovalAtTerminal(
		t, "yes\n", nil, "install", "--scope", "user", locator,
	)
	if err != nil {
		t.Fatalf("install from unregistered endpoint: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
	}
	if !strings.Contains(stderr, "Type yes to trust:") ||
		!strings.Contains(stderr, fixture.targetRoot) ||
		!strings.Contains(stderr, shortDigest(fixture.identity.RevisionDigest)) {
		t.Fatalf("guided install did not show the exact trust prompt:\n%s", stderr)
	}
	assertHostedLifecycleLock(t, fixture, hosted.server.URL, fixture.identity, *hosted.binding,
		hosted.packageDigest, hosted.archiveDigest, hosted.assessmentDigest)
	configBytes, err := os.ReadFile(fixture.userConfig)
	if err != nil {
		t.Fatalf("read guided user config: %v", err)
	}
	v4, err := config.LoadV4ConfigFromPath(fixture.userConfig)
	if err != nil {
		t.Fatalf("parse guided user config: %v\n%s", err, configBytes)
	}
	if !v4.HasHarnesses || !reflect.DeepEqual(v4.Harnesses, []string{"codex", "invented-app"}) {
		t.Fatalf("guided config selection = has-list:%v list:%v; want exactly [codex, invented-app]:\n%s",
			v4.HasHarnesses, v4.Harnesses, configBytes)
	}
	if got, err := os.ReadFile(filepath.Join(fixture.targetRoot, "mods", "sample", "guide.md")); err != nil ||
		!bytes.Equal(got, hosted.files[0].Bytes) {
		t.Fatalf("guided installed file = %q, %v", got, err)
	}
	if _, err := os.Lstat(repoConfig); !os.IsNotExist(err) {
		t.Fatalf("user-scoped install changed repository config: %v", err)
	}
}

func TestGuidedMarketplaceAdapterInstallRejectsChangedProfileHeadlessly(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	fixture, _, _ := newGuidedMarketplaceInstallFixture(t)
	stdout, stderr, err := executeTargetApprovalAtTerminal(
		t, "yes\n", nil, "install", "--scope", "user", "--accept-risk", "invented-app.mod/sample",
	)
	if err != nil || !strings.Contains(stderr, "Type yes to trust:") {
		t.Fatalf("interactive install of approved profile A: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
	}
	if output, err := executeCommand("install", "--scope", "user", "--yes", "invented-app.mod/sample"); err != nil {
		t.Fatalf("headless reinstall of the same profile revision: %v\n%s", err, output)
	}

	updated := fixture
	updated.profileBytes = bytes.Replace(
		fixture.profileBytes, []byte("label: Invented App"), []byte("label: Invented App Updated"), 1,
	)
	if bytes.Equal(updated.profileBytes, fixture.profileBytes) {
		t.Fatal("updated profile bytes did not change the fixture label")
	}
	if updated.identity.TargetID != fixture.identity.TargetID || updated.identity.SourceID != fixture.identity.SourceID {
		t.Fatalf("updated profile identity changed target/source: before=%+v after=%+v", fixture.identity, updated.identity)
	}
	updatedDigest := sha256.Sum256(updated.profileBytes)
	updated.identity.RevisionDigest = fmt.Sprintf("sha256:%x", updatedDigest)
	alternate := newHostedPlaceFixture(t, updated)
	locator := fmt.Sprintf("%s/r/tools/invented-app.mod/sample", alternate.server.URL)

	configBefore := snapshotTargetStateTree(t, fixture.userConfig)
	lockBefore := snapshotTargetStateTree(t, fixture.userLock)
	stateBefore := snapshotTargetStateTree(t, fixture.stateRoot)
	targetBefore := snapshotTargetStateTree(t, fixture.targetRoot)
	cacheRoot := filepath.Join(fixture.home, ".cache")
	cacheBefore := snapshotTargetStateTree(t, cacheRoot)

	output, err := executeCommand("install", "--scope", "user", "--yes", locator)
	if err == nil || !strings.Contains(err.Error(), "target.approval.context-changed") {
		t.Fatalf("headless install of changed profile B = %v\n%s; want target.approval.context-changed", err, output)
	}
	if got := alternate.requests.packageRevision.Load(); got == 0 {
		t.Fatal("changed-profile install did not resolve package metadata")
	}
	if profileRevision, profileInspection, profileContent, archive := alternate.requests.profileRevision.Load(),
		alternate.requests.profileInspection.Load(), alternate.requests.profileContent.Load(), alternate.requests.archive.Load(); profileRevision != 0 ||
		profileInspection != 0 || profileContent != 0 || archive != 0 {
		t.Fatalf("changed-profile install fetched profile or package content: profile revision=%d inspection=%d content=%d archive=%d",
			profileRevision, profileInspection, profileContent, archive)
	}
	assertTargetStateTreeUnchanged(t, configBefore, fixture.userConfig)
	assertTargetStateTreeUnchanged(t, lockBefore, fixture.userLock)
	assertTargetStateTreeUnchanged(t, stateBefore, fixture.stateRoot)
	assertTargetStateTreeUnchanged(t, targetBefore, fixture.targetRoot)
	assertTargetStateTreeUnchanged(t, cacheBefore, cacheRoot)
}

func newGuidedMarketplaceInstallFixture(t *testing.T) (targetApprovalFixture, *hostedPlaceFixture, string) {
	t.Helper()
	fixture := newTargetApprovalFixture(t)
	hosted := newHostedPlaceFixture(t, fixture)
	return fixture, hosted, writeGuidedMinimalConfig(t, fixture, hosted.server.URL)
}

func writeGuidedMinimalConfig(t *testing.T, fixture targetApprovalFixture, endpoint string) string {
	t.Helper()
	minimalConfig := fmt.Sprintf("apiVersion: agent-marketplace/v4\nsources:\n  hosted: {marketplace: %s}\n", endpoint)
	if err := os.WriteFile(fixture.userConfig, []byte(minimalConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(fixture.userLock); err != nil {
		t.Fatal(err)
	}
	return minimalConfig
}

// spec: target-profile-place/identical-unowned-file-refuses-the-package
func TestGuidedMarketplaceAdapterInstallRefusesUnownedCollision(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	fixture, hosted, minimalConfig := newGuidedMarketplaceInstallFixture(t)
	collisionPath := filepath.Join(fixture.targetRoot, "mods", "sample", "guide.md")
	if err := os.MkdirAll(filepath.Dir(collisionPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(collisionPath, hosted.files[0].Bytes, 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := executeTargetApprovalAtTerminal(t, "yes\n", nil,
		"install", "--scope", "user", "invented-app.mod/sample")
	if err == nil || !strings.Contains(err.Error(), "target.place.install-incomplete") {
		t.Fatalf("install with identical unowned collision = %v\n%s\n%s; want target.place.install-incomplete",
			err, stdout, stderr)
	}
	if strings.Contains(stdout, "Installed") || strings.Contains(stdout, "✓") {
		t.Fatalf("incomplete install printed success output:\n%s", stdout)
	}
	if got, err := os.ReadFile(collisionPath); err != nil || !bytes.Equal(got, hosted.files[0].Bytes) {
		t.Fatalf("unmanaged collision bytes = %q, %v", got, err)
	}
	if got, err := os.ReadFile(fixture.userConfig); err != nil || string(got) != minimalConfig {
		t.Fatalf("config after incomplete install = %q, %v; want original bytes", got, err)
	}
	if _, err := os.Lstat(fixture.userLock); !os.IsNotExist(err) {
		t.Fatalf("incomplete install left user lock: %v", err)
	}
}

func guidedAggregateProfileYAML() []byte {
	return []byte(strings.Replace(
		targetApproveProfileYAML,
		"kinds: {mod: {deliver: place, into: [mods/]}}",
		"aggregates: {keys: {file: keys.json, format: json, fragment: payload/keys.json, containers: [global], on_edit: cede}}\n"+
			"kinds: {mod: {deliver: place, into: [mods/], aggregates: [keys]}}",
		1,
	))
}

// spec: target-profile-place/guided-install-trusts-enables-and-syncs-a-scoped-adapter-resource
func TestGuidedMarketplaceAdapterInstallRefusesUnownedAggregateConflict(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	fixture := newTargetApprovalFixtureWithProfile(t, guidedAggregateProfileYAML())
	files := []targetprofile.PackageFile{
		{
			SourcePath: "payload/guide.md", DestinationPath: "mods/sample/guide.md",
			Mode: 0o644, Bytes: []byte("owned place package\n"),
		},
		{
			SourcePath: "payload/keys.json", DestinationPath: "keys.json", Aggregate: "keys",
			Mode: 0o644, Bytes: []byte(`{"global":{"collision":{"key":"alt+n"}}}`),
		},
	}
	hosted := newHostedPlaceFixtureWithFiles(t, fixture, files)
	minimalConfig := writeGuidedMinimalConfig(t, fixture, hosted.server.URL)

	// A soft aggregate conflict removes the package from the committed upserts
	// without a hard error, so the sync commits the target while the selected
	// package is not owned; the guided install must refuse success.
	aggregatePath := filepath.Join(fixture.targetRoot, "keys.json")
	userKeys := []byte(`{"global":{"collision":{"key":"user"}}}`)
	if err := os.WriteFile(aggregatePath, userKeys, 0o600); err != nil {
		t.Fatal(err)
	}
	guidePath := filepath.Join(fixture.targetRoot, "mods", "sample", "guide.md")

	stdout, stderr, err := executeTargetApprovalAtTerminal(t, "yes\n", nil,
		"install", "--scope", "user", "invented-app.mod/sample")
	if err == nil || !strings.Contains(err.Error(), "does not own the selected package") {
		t.Fatalf("install with unowned aggregate conflict = %v\n%s\n%s; want ownership refusal",
			err, stdout, stderr)
	}
	if strings.Contains(stdout, "Installed") || strings.Contains(stdout, "✓") {
		t.Fatalf("uncommitted install printed success output:\n%s", stdout)
	}
	if got, readErr := os.ReadFile(aggregatePath); readErr != nil || !bytes.Equal(got, userKeys) {
		t.Fatalf("unmanaged aggregate bytes = %q, %v", got, readErr)
	}
	if _, statErr := os.Lstat(guidePath); !os.IsNotExist(statErr) {
		t.Fatalf("refused install placed guide file: %v", statErr)
	}
	if got, readErr := os.ReadFile(fixture.userConfig); readErr != nil || string(got) != minimalConfig {
		t.Fatalf("config after uncommitted install = %q, %v; want original bytes", got, readErr)
	}
	if _, err := os.Lstat(fixture.userLock); !os.IsNotExist(err) {
		t.Fatalf("uncommitted install left user lock: %v", err)
	}

	// Positive control: removing the unmanaged conflict lets the same install
	// complete and own the selected package.
	if err := os.Rename(aggregatePath, filepath.Join(fixture.home, "moved-keys.json")); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err = executeTargetApprovalAtTerminal(t, "yes\n", nil,
		"install", "--scope", "user", "invented-app.mod/sample")
	if err != nil {
		t.Fatalf("guided install after removing conflict = %v\n%s\n%s", err, stdout, stderr)
	}
	if got, readErr := os.ReadFile(guidePath); readErr != nil || !bytes.Equal(got, files[0].Bytes) {
		t.Fatalf("installed file after removing conflict = %q, %v", got, readErr)
	}
}

// spec: target-profile-place/guided-install-trusts-enables-and-syncs-a-scoped-adapter-resource
func TestGuidedMarketplaceAdapterInstallRejectsConfigChangeAfterPrompt(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	fixture, hosted, minimalConfig := newGuidedMarketplaceInstallFixture(t)
	targetBefore := snapshotTargetStateTree(t, fixture.targetRoot)
	stateBefore := snapshotTargetStateTree(t, fixture.stateRoot)
	cacheRoot := filepath.Join(fixture.home, ".cache")
	if err := os.MkdirAll(cacheRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	cacheBefore := snapshotTargetStateTree(t, cacheRoot)
	changedConfig := minimalConfig + "# concurrent edit after trust prompt\n"
	prompted := false

	stdout, stderr, err := executeTargetApprovalAtTerminal(t, "yes\n", func() {
		prompted = true
		if writeErr := os.WriteFile(fixture.userConfig, []byte(changedConfig), 0o600); writeErr != nil {
			t.Errorf("write concurrent user config: %v", writeErr)
		}
	}, "install", "--scope", "user", "invented-app.mod/sample")
	if !prompted || err == nil || !errors.Is(err, dependencytxn.ErrGenerationConflict) {
		t.Fatalf("install after config change = %v\n%s\n%s; want generation conflict after prompt",
			err, stdout, stderr)
	}
	if strings.Contains(stdout, "Installed") || strings.Contains(stdout, "✓") {
		t.Fatalf("generation-conflicted install printed success output:\n%s", stdout)
	}
	if got, readErr := os.ReadFile(fixture.userConfig); readErr != nil || string(got) != changedConfig {
		t.Fatalf("concurrent config bytes = %q, %v; want preserved edit", got, readErr)
	}
	if _, err := os.Lstat(fixture.userLock); !os.IsNotExist(err) {
		t.Fatalf("generation-conflicted install created user lock: %v", err)
	}
	if got := hosted.requests.archive.Load(); got != 0 {
		t.Fatalf("generation-conflicted install fetched package archive: %d", got)
	}
	if receipts, err := filepath.Glob(filepath.Join(fixture.stateRoot, "target-approval-*.json")); err != nil || len(receipts) != 0 {
		t.Fatalf("generation-conflicted install receipts = %v, %v; want none", receipts, err)
	}
	assertTargetStateTreeUnchanged(t, targetBefore, fixture.targetRoot)
	assertTargetStateTreeUnchanged(t, stateBefore, fixture.stateRoot)
	assertTargetStateTreeUnchanged(t, cacheBefore, cacheRoot)
}

// spec: target-profile-place/guided-install-trusts-enables-and-syncs-a-scoped-adapter-resource
func TestGuidedMarketplaceAdapterInstallRejectsRootChangeAfterPrompt(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	fixture, hosted, minimalConfig := newGuidedMarketplaceInstallFixture(t)
	changedRoot := filepath.Join(fixture.home, "moved-invented-app")
	if err := os.MkdirAll(changedRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	configBefore := snapshotTargetStateTree(t, fixture.userConfig)
	targetBefore := snapshotTargetStateTree(t, fixture.targetRoot)
	changedRootBefore := snapshotTargetStateTree(t, changedRoot)
	stateBefore := snapshotTargetStateTree(t, fixture.stateRoot)
	cacheRoot := filepath.Join(fixture.home, ".cache")
	if err := os.MkdirAll(cacheRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	cacheBefore := snapshotTargetStateTree(t, cacheRoot)
	prompted := false

	stdout, stderr, err := executeTargetApprovalAtTerminal(t, "yes\n", func() {
		prompted = true
		t.Setenv("INVENTED_APP_HOME", changedRoot)
	}, "install", "--scope", "user", "invented-app.mod/sample")
	if !prompted || err == nil || !strings.Contains(err.Error(), "target.approval.root-mismatch") {
		t.Fatalf("install after root change = %v\n%s\n%s; want target.approval.root-mismatch after prompt",
			err, stdout, stderr)
	}
	if !strings.Contains(stderr, fixture.targetRoot) || strings.Contains(stderr, changedRoot) {
		t.Fatalf("trust prompt did not present the confirmed canonical root %q:\n%s", fixture.targetRoot, stderr)
	}
	if strings.Contains(stdout, "Installed") || strings.Contains(stdout, "✓") {
		t.Fatalf("root-mismatched install printed success output:\n%s", stdout)
	}
	if got, readErr := os.ReadFile(fixture.userConfig); readErr != nil || string(got) != minimalConfig {
		t.Fatalf("user config after root-mismatch refusal = %q, %v; want original bytes", got, readErr)
	}
	if _, err := os.Lstat(fixture.userLock); !os.IsNotExist(err) {
		t.Fatalf("root-mismatched install created user lock: %v", err)
	}
	if got := hosted.requests.archive.Load(); got != 0 {
		t.Fatalf("root-mismatched install fetched package archive: %d", got)
	}
	if receipts, err := filepath.Glob(filepath.Join(fixture.stateRoot, "target-approval-*.json")); err != nil || len(receipts) != 0 {
		t.Fatalf("root-mismatched install receipts = %v, %v; want none", receipts, err)
	}
	assertTargetStateTreeUnchanged(t, configBefore, fixture.userConfig)
	assertTargetStateTreeUnchanged(t, targetBefore, fixture.targetRoot)
	assertTargetStateTreeUnchanged(t, changedRootBefore, changedRoot)
	assertTargetStateTreeUnchanged(t, stateBefore, fixture.stateRoot)
	assertTargetStateTreeUnchanged(t, cacheBefore, cacheRoot)
}
