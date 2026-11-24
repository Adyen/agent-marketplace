package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

type moderationReviewResponse struct {
	RegistryID         store.RegistryID         `json:"registry_id"`
	Kind               string                   `json:"kind"`
	Name               string                   `json:"name"`
	Status             string                   `json:"status"`
	ContentDigest      store.RevisionDigest     `json:"content_digest"`
	EvidenceDigest     string                   `json:"evidence_digest"`
	ReviewToken        string                   `json:"review_token"`
	AssessmentDecision store.AssessmentDecision `json:"assessment_decision"`
	Findings           []store.Finding          `json:"findings"`
	AdvisoryReports    []store.AdvisoryReport   `json:"advisory_reports"`
}

type moderationListResponse struct {
	Resources []moderationReviewResponse `json:"resources"`
}

// spec: marketplace-resource-moderation/review-one-source-resource
func TestAdminResourceModeration(t *testing.T) {
	server, handler := adminHTTPFixture(t)
	ctx := context.Background()
	meta := server.meta
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const registryID = store.RegistryID("private-source")
	const otherRegistryID = store.RegistryID("other-source")
	for _, id := range []store.RegistryID{registryID, otherRegistryID} {
		must(meta.PutRegistry(ctx, store.Registry{
			ID: id, Slug: string(id), Ref: "main", Acquisition: store.AcquisitionIndexOnly,
			Listed: false,
		}))
	}

	primary := store.ResourceCoordinate{Marketplace: "admin-test", Registry: registryID, Kind: KindSkill, Name: "review"}
	sibling := store.ResourceCoordinate{Marketplace: "admin-test", Registry: registryID, Kind: KindSkill, Name: "sibling"}
	sameNameElsewhere := store.ResourceCoordinate{Marketplace: "admin-test", Registry: otherRegistryID, Kind: KindSkill, Name: "review"}
	manifest := store.RevisionDigest("sha256:" + strings.Repeat("f", 64))
	saveAssessment := func(assessment store.ResourceAssessment) store.ResourceAssessment {
		t.Helper()
		assessment.AssessmentDigest = ""
		assessment, err := store.FinalizeResourceAssessment(assessment)
		must(err)
		must(meta.PutResourceAssessment(ctx, assessment))
		must(meta.SetCurrentResourceAssessment(ctx, assessment))
		return assessment
	}
	publish := func(coordinate store.ResourceCoordinate, digestChar, commitChar string, findings []store.Finding, reports []store.AdvisoryReport) store.ResourceAssessment {
		t.Helper()
		revision := store.ResourceRevision{
			Coordinate: coordinate, ContentDigest: store.RevisionDigest("sha256:" + strings.Repeat(digestChar, 64)),
		}
		assessment := publishSourcedAssessedTestRevision(ctx, t, meta, revision, store.AssessmentDecisionWarn, manifest,
			strings.Repeat(commitChar, 40), "", "")
		assessment.Findings, assessment.AdvisoryReports = findings, reports
		assessment.InspectionManifestDigest = manifest
		assessment.AssessedAt = time.Unix(2, 0).UTC()
		return saveAssessment(assessment)
	}
	primaryAssessment := publish(primary, "a", "a", []store.Finding{{
		Code: "unsafe-process", Severity: "high", Policy: "warn", Message: "Avoid process execution.",
		Location: &store.FindingLocation{Path: "SKILL.md", Line: 4},
	}, {
		Code: "embedded-secret", Severity: "medium", Policy: "warn", Message: "Review embedded credentials.",
	}}, []store.AdvisoryReport{{
		Tool: "skillspector", Version: "2.13.6", Status: store.AdvisoryPartial, Reason: "coverage_gaps",
		Findings: []store.AdvisoryFinding{
			{Code: "unsafe-process", Severity: "high", Summary: "Avoid process execution.", Path: "SKILL.md"},
			{Code: "embedded-secret", Severity: "medium", Summary: "Review embedded credentials.", Path: "SKILL.md"},
		},
	}, {
		Tool: "static-check", Version: "1.4.0", Status: store.AdvisoryComplete,
	}})
	publish(sibling, "b", "a", nil, nil)
	publish(sameNameElsewhere, "c", "c", nil, nil)
	catalogVersion := func() store.CatalogVersion {
		t.Helper()
		page, err := meta.ReadCatalogProjectionPage(ctx, store.CatalogProjectionPageRequest{Marketplace: "admin-test", Limit: 1})
		must(err)
		return page.CatalogVersion
	}

	request := func(method, path, payload, groups string) *httptest.ResponseRecorder {
		t.Helper()
		r := adminAuthRequest(method)
		r.URL.Path = path
		if payload != "" {
			r.Body = httptest.NewRequest(method, "/", strings.NewReader(payload)).Body
		}
		if groups != "" {
			r.Header.Set("X-Test-Groups", groups)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	list := func(registry store.RegistryID) moderationListResponse {
		t.Helper()
		w := request(http.MethodGet, "/api/v1/admin/registries/"+string(registry)+"/resources", "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("list %s: %d %s", registry, w.Code, w.Body.String())
		}
		var got moderationListResponse
		must(json.Unmarshal(w.Body.Bytes(), &got))
		return got
	}
	primaryReview := func() moderationReviewResponse {
		t.Helper()
		for _, resource := range list(registryID).Resources {
			if resource.Name == primary.Name {
				return resource
			}
		}
		t.Fatalf("private source did not return %s", primary)
		return moderationReviewResponse{}
	}
	moderate := func(coordinate store.ResourceCoordinate, action, token, extra string) *httptest.ResponseRecorder {
		t.Helper()
		payload := `{"action":` + `"` + action + `","review_token":` + `"` + token + `"` + extra + `}`
		return request(http.MethodPost, "/api/v1/admin/registries/"+string(coordinate.Registry)+"/resources/"+coordinate.Kind+"/"+coordinate.Name+"/moderation", payload, "")
	}
	decodeReview := func(w *httptest.ResponseRecorder) moderationReviewResponse {
		t.Helper()
		if w.Code != http.StatusOK {
			t.Fatalf("moderation action: %d %s", w.Code, w.Body.String())
		}
		var review moderationReviewResponse
		must(json.Unmarshal(w.Body.Bytes(), &review))
		return review
	}

	initial := list(registryID)
	if len(initial.Resources) != 2 {
		t.Fatalf("unlisted source resources = %d, want 2", len(initial.Resources))
	}
	current := primaryReview()
	staleReviewToken := current.ReviewToken
	if current.Status != "unreviewed" || current.RegistryID != registryID || current.Kind != KindSkill ||
		current.AssessmentDecision != store.AssessmentDecisionWarn || len(current.Findings) != 2 ||
		len(current.AdvisoryReports) != 2 || current.EvidenceDigest == "" || current.ReviewToken == "" {
		t.Fatalf("current resource review = %+v", current)
	}
	primaryAssessment.AssessedAt = time.Unix(3, 0).UTC()
	slices.Reverse(primaryAssessment.Findings)
	slices.Reverse(primaryAssessment.AdvisoryReports)
	for i := range primaryAssessment.AdvisoryReports {
		slices.Reverse(primaryAssessment.AdvisoryReports[i].Findings)
	}
	primaryAssessment = saveAssessment(primaryAssessment)
	if refreshed := primaryReview(); refreshed.EvidenceDigest != current.EvidenceDigest || refreshed.ReviewToken != current.ReviewToken {
		t.Fatalf("timestamp-only assessment refresh changed review identity: %+v", refreshed)
	}
	primaryAssessment.Findings[0].Message = "Avoid shell execution."
	primaryAssessment = saveAssessment(primaryAssessment)
	changed := primaryReview()
	if changed.EvidenceDigest == current.EvidenceDigest || changed.ReviewToken == current.ReviewToken {
		t.Fatalf("changed finding kept the prior review identity: %+v", changed)
	}
	current = changed
	unauthorized := request(http.MethodPost,
		"/api/v1/admin/registries/"+string(registryID)+"/resources/"+string(KindSkill)+"/review/moderation",
		`{"action":"reject","review_token":"`+current.ReviewToken+`"}`, `["catalog-users"]`)
	if unauthorized.Code != http.StatusForbidden || primaryReview().Status != "unreviewed" {
		t.Fatalf("unauthorized review changed state: %d %s", unauthorized.Code, unauthorized.Body.String())
	}

	versionBeforeAccept := catalogVersion()
	accepted := moderate(primary, "accept", current.ReviewToken, "")
	if versionAfterAccept := catalogVersion(); versionAfterAccept <= versionBeforeAccept {
		t.Fatalf("accepted moderation did not advance catalog version: before=%d after=%d", versionBeforeAccept, versionAfterAccept)
	}
	acceptedReview := decodeReview(accepted)
	if acceptedReview.Status != "accepted" || acceptedReview.EvidenceDigest != current.EvidenceDigest {
		t.Fatalf("accepted review = %+v", acceptedReview)
	}

	versionBeforeStaleDecision := catalogVersion()
	stale := moderate(primary, "reject", staleReviewToken, "")
	if stale.Code != http.StatusConflict || !strings.Contains(stale.Body.String(), `"code":"stale_resource_review"`) {
		t.Fatalf("stale action: %d %s", stale.Code, stale.Body.String())
	}
	if got, versionAfterStale := primaryReview(), catalogVersion(); got.Status != "accepted" || versionAfterStale != versionBeforeStaleDecision {
		t.Fatalf("stale action changed state or catalog version: status=%q version=%d want=%d", got.Status, versionAfterStale, versionBeforeStaleDecision)
	}
	refused := moderate(primary, "reject", acceptedReview.ReviewToken, `,"unknown":true`)
	if refused.Code != http.StatusBadRequest || primaryReview().Status != "accepted" {
		t.Fatalf("refused action changed state: %d %s", refused.Code, refused.Body.String())
	}

	rejected := moderate(primary, "reject", acceptedReview.ReviewToken, "")
	rejectedReview := decodeReview(rejected)
	if rejectedReview.Status != "rejected" {
		t.Fatalf("rejected status = %q", rejectedReview.Status)
	}
	lifted := moderate(primary, "lift", rejectedReview.ReviewToken, "")
	liftedReview := decodeReview(lifted)
	if liftedReview.Status != "accepted" {
		t.Fatalf("lifted status = %q, want prior acceptance to remain", liftedReview.Status)
	}
	for _, review := range list(registryID).Resources {
		if review.Name == sibling.Name && review.Status != "unreviewed" {
			t.Fatalf("sibling review status = %q", review.Status)
		}
	}
	other := list(otherRegistryID)
	if len(other.Resources) != 1 || other.Resources[0].Name != primary.Name || other.Resources[0].Status != "unreviewed" {
		t.Fatalf("same-name resource in another registry = %+v", other.Resources)
	}

	primaryAssessment.Findings[0].Message = "Changed finding after acceptance."
	primaryAssessment = saveAssessment(primaryAssessment)
	if got := primaryReview(); got.Status != "unreviewed" {
		t.Fatalf("changed security evidence retained acceptance: %q", got.Status)
	}
	newer := publish(primary, "d", "d", nil, nil)
	must(meta.SetRegistryHead(ctx, registryID, strings.Repeat("d", 40), strings.Repeat("a", 40)))
	revised := primaryReview()
	if revised.Status != "unreviewed" || revised.ContentDigest != newer.ContentDigest {
		t.Fatalf("changed content did not require review: %+v", revised)
	}
	moderate(primary, "reject", revised.ReviewToken, "")
	latestPublished := publish(primary, "0", "e", nil, nil)
	must(meta.SetRegistryHead(ctx, registryID, strings.Repeat("e", 40), strings.Repeat("d", 40)))
	currentRevision := primaryReview()
	if currentRevision.ContentDigest != latestPublished.ContentDigest || currentRevision.Status != "rejected" {
		t.Fatalf("current published resource lost rejection: %+v", currentRevision)
	}
}
