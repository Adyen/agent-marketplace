package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

// spec: marketplace-web-ui/published-host-package-detail-omits-local-readiness-claims
// spec: marketplace-web-ui/unverified-kind-or-assessment-warning-stays-visible-in-marketplace-web-ui
func TestPublishedPlaceEvidenceOmitAndRefuseBranches(t *testing.T) {
	server, _, _, _, _ := managedRouteFixture(t)
	_, identity, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatal(err)
	}
	files := []targetprofile.PackageFile{{
		SourcePath: "theme.json", DestinationPath: "themes/midnight-theme.json",
		Mode: 0o644, Bytes: []byte(`{"background":"#101010"}`),
	}}
	artifact, err := hccartifact.NewPlaceArtifact("herdr-app/theme", "midnight-theme", identity, files)
	if err != nil {
		t.Fatal(err)
	}
	_, archive, archiveDigest, err := hccartifact.EncodeArchives(artifact)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.blobs.Put(t.Context(), store.ArchiveDigest(archiveDigest), archive); err != nil {
		t.Fatal(err)
	}

	revisionFor := func(profile targetprofile.Identity, kind string, digest store.ArchiveDigest) store.AssessedResourceRevision {
		return store.AssessedResourceRevision{
			ResourceRevision: store.ResourceRevision{
				Coordinate: store.ResourceCoordinate{
					Marketplace: "market", Registry: "reg", Kind: kind, Name: "midnight-theme",
				},
				ContentDigest: store.RevisionDigest(artifact.Manifest.ContentDigest),
				ArchiveDigest: digest,
			},
			Assessment: store.ResourceAssessment{
				HostPackageIdentity: &targetprofile.Binding{ProfileIdentity: profile},
			},
		}
	}
	unknownTarget := targetprofile.Identity{
		TargetID: "invented-app", SourceID: "builtin:agent-marketplace",
		RevisionDigest: "sha256:" + strings.Repeat("a", 64),
	}
	mismatchedIdentity := identity
	mismatchedIdentity.RevisionDigest = "sha256:" + strings.Repeat("b", 64)
	missingArchiveDigest := store.ArchiveDigest("sha256:" + strings.Repeat("f", 64))

	tests := []struct {
		name        string
		revision    store.AssessedResourceRevision
		wantOmitted bool
		wantError   bool
	}{
		{
			name:        "unknown built-in target",
			revision:    revisionFor(unknownTarget, "invented-app/mod", store.ArchiveDigest(archiveDigest)),
			wantOmitted: true,
		},
		{
			name:        "profile identity mismatch",
			revision:    revisionFor(mismatchedIdentity, "herdr-app/theme", store.ArchiveDigest(archiveDigest)),
			wantOmitted: true,
		},
		{
			name:        "missing archive blob",
			revision:    revisionFor(identity, "herdr-app/theme", missingArchiveDigest),
			wantOmitted: true,
		},
		{
			name:      "unscoped kind",
			revision:  revisionFor(identity, "skill", store.ArchiveDigest(archiveDigest)),
			wantError: true,
		},
		{
			name:      "target mismatch",
			revision:  revisionFor(identity, "other-app/theme", store.ArchiveDigest(archiveDigest)),
			wantError: true,
		},
		{
			name:      "unknown local kind",
			revision:  revisionFor(identity, "herdr-app/unknown", store.ArchiveDigest(archiveDigest)),
			wantError: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			evidence, err := server.publishedPlaceEvidence(t.Context(), test.revision)
			if (err != nil) != test.wantError {
				t.Fatalf("publishedPlaceEvidence error = %v, wantError %t", err, test.wantError)
			}
			if !test.wantError && (evidence == nil) != test.wantOmitted {
				t.Fatalf("publishedPlaceEvidence = %#v, wantOmitted %t", evidence, test.wantOmitted)
			}
		})
	}
}

// spec: marketplace-web-ui/published-host-package-detail-omits-local-readiness-claims
// spec: marketplace-web-ui/unverified-kind-or-assessment-warning-stays-visible-in-marketplace-web-ui
func TestScopedRevisionPublishesOnlyDeclaredEvidenceWhenOptedIn(t *testing.T) {
	server, meta, _, handler, _ := managedRouteFixture(t)
	server.cfg.Management.Mode = "file"
	_, identity, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatal(err)
	}
	files := []targetprofile.PackageFile{{
		SourcePath: "theme.json", DestinationPath: "themes/midnight-theme.json",
		Mode: 0o644, Bytes: []byte(`{"background":"#101010"}`),
	}}
	canonical, err := hccartifact.NewPlaceArtifactWithMetadata(
		"herdr-app/theme", "midnight-theme", identity, files,
		[]string{"Select the theme in Herdr app settings"},
	)
	if err != nil {
		t.Fatal(err)
	}
	archive, _, archiveDigest, err := hccartifact.EncodeArchives(canonical)
	if err != nil {
		t.Fatal(err)
	}
	canonical.Manifest.ArchiveDigest = archiveDigest
	if err := server.blobs.Put(t.Context(), store.ArchiveDigest(archiveDigest), archive); err != nil {
		t.Fatal(err)
	}
	coordinate := store.ResourceCoordinate{
		Marketplace: "market", Registry: "reg", Kind: "herdr-app/theme", Name: "midnight-theme",
	}
	assessment := meta.rev.Assessment
	assessment.Coordinate = coordinate
	assessment.ContentDigest = store.RevisionDigest(canonical.Manifest.ContentDigest)
	assessment.HostPackageIdentity = canonical.Manifest.HostPackageIdentity
	assessment.AssessmentDigest = ""
	assessment, err = store.FinalizeResourceAssessment(assessment)
	if err != nil {
		t.Fatal(err)
	}
	revision := store.AssessedResourceRevision{
		ResourceRevision: store.ResourceRevision{
			Coordinate: coordinate, ContentDigest: store.RevisionDigest(canonical.Manifest.ContentDigest),
			ArchiveDigest: store.ArchiveDigest(archiveDigest),
			Requires:      `[{"kind":"herdr-app/mod","name":"pane-switcher"}]`,
		},
		Assessment: assessment,
		Occurrence: store.ResourceOccurrence{
			Coordinate: coordinate, ContentDigest: store.RevisionDigest(canonical.Manifest.ContentDigest),
			Commit: strings.Repeat("a", 40), ManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("b", 64)),
		},
	}
	meta.rev = revision
	meta.owners = []store.AssessedResourceRevision{revision}
	path := "/api/v1/resources/source/herdr-app%2Ftheme/midnight-theme/revisions/" +
		string(revision.ContentDigest)
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set(placeFeaturesHeader, TargetProfilePlaceFeature)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("opted-in revision status = %d: %s", response.Code, response.Body.String())
	}
	var got resourceRevisionDTO
	if err := json.NewDecoder(response.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	evidence := got.PublishedEvidence
	if evidence == nil || evidence.TargetID != "herdr-app" ||
		evidence.ProfileRevision != identity.RevisionDigest ||
		evidence.PackageRevision != string(revision.ContentDigest) ||
		evidence.Verification.Outcome != "not-configured" || evidence.Verification.Verified ||
		len(evidence.ManualSetup) != 1 || evidence.ManualSetup[0] != "Select the theme in Herdr app settings" ||
		len(evidence.Requires) != 1 || evidence.Requires[0].Kind != "herdr-app/mod" {
		t.Fatalf("published evidence = %#v", evidence)
	}
	encoded, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	for _, local := range []string{"/Users/", "/home/", "local_path", "runtime_evidence"} {
		if strings.Contains(string(encoded), local) {
			t.Fatalf("published evidence exposed local state %q: %s", local, encoded)
		}
	}
}

func TestScopedExactRevisionRequiresOptInAndBinding(t *testing.T) {
	server, meta, _, _, _ := managedRouteFixture(t)
	server.cfg.Management.Mode = "file"
	revision := boundPlaceRevision(t, meta.rev)
	coordinate := revision.Coordinate
	binding := revision.Assessment.HostPackageIdentity
	meta.rev = revision
	path := "/api/v1/resources/source/invented-app%2Fmod/sample/revisions/" + string(revision.ContentDigest)
	request := func(values ...string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		for _, value := range values {
			req.Header.Add("X-Agent-Marketplace-Features", value)
		}
		return req
	}
	assertVary := func(response *httptest.ResponseRecorder) {
		t.Helper()
		if !strings.Contains(strings.Join(response.Header().Values("Vary"), ","), "X-Agent-Marketplace-Features") {
			t.Fatalf("Vary = %q, want X-Agent-Marketplace-Features", response.Header().Values("Vary"))
		}
	}

	response := httptest.NewRecorder()
	server.handleResources(response, request(TargetProfilePlaceFeature))
	if response.Code != http.StatusOK {
		t.Fatalf("opted-in exact revision status = %d: %s", response.Code, response.Body.String())
	}
	assertVary(response)
	var got store.AssessedResourceRevision
	if err := json.NewDecoder(response.Body).Decode(&got); err != nil {
		t.Fatalf("decode exact revision: %v", err)
	}
	if got.Coordinate != coordinate || got.ArchiveDigest != revision.ArchiveDigest ||
		got.Assessment.HostPackageIdentity == nil || *got.Assessment.HostPackageIdentity != *binding {
		t.Fatalf("exact revision = %+v, want coordinate, archive and binding", got)
	}
	if err := got.Assessment.Validate(); err != nil {
		t.Fatalf("response assessment validation: %v", err)
	}

	for _, headers := range [][]string{nil, {TargetProfilePlaceFeature, TargetProfilePlaceFeature}} {
		response = httptest.NewRecorder()
		server.handleResources(response, request(headers...))
		if response.Code == http.StatusOK || strings.Contains(response.Body.String(), "host_package_identity") ||
			strings.Contains(response.Body.String(), "builtin:agent-marketplace") {
			t.Fatalf("legacy/duplicate-feature response = %d/%s, want refusal without binding", response.Code, response.Body.String())
		}
		assertVary(response)
	}

	malformed := revision
	malformedAssessment := malformed.Assessment
	malformedBinding := *malformedAssessment.HostPackageIdentity
	malformedBinding.DeliveryMappingDigest = "sha256:" + strings.Repeat("c", 64)
	malformedAssessment.HostPackageIdentity = &malformedBinding
	malformed.Assessment = malformedAssessment
	meta.rev = malformed
	response = httptest.NewRecorder()
	server.handleResources(response, request(TargetProfilePlaceFeature))
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("malformed stored binding status = %d, want 500: %s", response.Code, response.Body.String())
	}
}

func boundPlaceRevision(t *testing.T, revision store.AssessedResourceRevision) store.AssessedResourceRevision {
	t.Helper()
	coordinate := store.ResourceCoordinate{Marketplace: "market", Registry: "reg", Kind: "invented-app/mod", Name: "sample"}
	revision.Coordinate = coordinate
	revision.Occurrence.Coordinate = coordinate
	assessment := revision.Assessment
	assessment.Coordinate = coordinate
	assessment.ContentDigest = revision.ContentDigest
	profileDigest := "sha256:" + strings.Repeat("b", 64)
	assessment.HostPackageIdentity = &targetprofile.Binding{
		PackageContentDigest:  string(revision.ContentDigest),
		DeliveryMappingDigest: "sha256:" + strings.Repeat("a", 64),
		ProfileDigest:         profileDigest,
		ProfileIdentity: targetprofile.Identity{
			TargetID: "invented-app", SourceID: "builtin:agent-marketplace", RevisionDigest: profileDigest,
		},
	}
	assessment.AssessmentDigest = ""
	var err error
	revision.Assessment, err = store.FinalizeResourceAssessment(assessment)
	if err != nil {
		t.Fatalf("FinalizeResourceAssessment: %v", err)
	}
	return revision
}
