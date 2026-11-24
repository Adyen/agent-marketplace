//go:build web_e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"

	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	mpconfig "github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

func TestMarketplaceResourceModerationBrowserFixture(t *testing.T) {
	fixture := adoptedModerationFixture(t, false)
	revision := moderateAssessmentForKind(t, fixture, "behavior-source-id", "skill", "skill-one", store.AssessmentDecisionWarn, "initial reviewed finding")
	revision.Assessment.AdvisoryReports = []store.AdvisoryReport{{
		Tool: "dependency-audit", Version: "1.0", Status: store.AdvisoryPartial, Reason: "One dependency source was unavailable",
		Findings: []store.AdvisoryFinding{{Code: "dependency-risk", Severity: "high", Summary: "A vulnerable dependency was reported", Path: "requirements.txt"}},
	}}
	revision.Assessment.AssessmentDigest = ""
	assessment, err := store.FinalizeResourceAssessment(revision.Assessment)
	if err != nil {
		t.Fatalf("finalize browser assessment: %v", err)
	}
	if err := persistModerationAssessment(fixture, assessment); err != nil {
		t.Fatalf("store browser assessment: %v", err)
	}

	origin := os.Getenv("E2E_RESOURCE_MODERATION_ORIGIN")
	readyFile := os.Getenv("E2E_RESOURCE_MODERATION_READY_FILE")
	if origin == "" || readyFile == "" {
		t.Fatal("resource moderation browser fixture needs its isolated proxy origin and ready file")
	}
	fixture.cfg.Admin = mpconfig.Administration{
		Enabled: true, AllowInsecureLocalhost: true,
		TrustedProxies: []string{"127.0.0.1/32"},
		Origin:         origin,
		Issuer:         "resource-moderation-browser-test",
		SubjectHeader:  "X-E2E-Admin-Subject",
		GroupsHeader:   "X-E2E-Admin-Groups",
		AdminUsers:     []string{"resource-moderation-admin"},
		Authentication: mpconfig.AdminAuthentication{Mode: mpconfig.AdminAuthTrustedProxy},
	}
	publicHandler := mpapi.NewServer(fixture.cfg, fixture.meta, fixture.blobs).PublicHandler()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/__test/healthz":
			health := r.Clone(r.Context())
			health.URL.Path = "/healthz"
			publicHandler.ServeHTTP(w, health)
		case "/__test/assessment":
			updateBrowserFixtureAssessment(w, r, fixture)
		default:
			publicHandler.ServeHTTP(w, r)
		}
	})
	fixture.setHandler(handler)
	if err := os.WriteFile(readyFile, []byte(fixture.server.URL), 0o600); err != nil {
		t.Fatalf("write Marketplace API fixture address: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
}

func updateBrowserFixtureAssessment(w http.ResponseWriter, r *http.Request, fixture *marketplaceBehaviorFixture) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		Message string `json:"message"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || strings.TrimSpace(request.Message) == "" || len(request.Message) > 160 {
		http.Error(w, "invalid assessment update", http.StatusBadRequest)
		return
	}
	coordinate := store.ResourceCoordinate{
		Marketplace: store.MarketplaceID(fixture.cfg.Instance.ID),
		Registry:    "behavior-source-id", Kind: "skill", Name: "skill-one",
	}
	revision, err := fixture.meta.GetLatestResourceRevision(r.Context(), coordinate)
	if err != nil {
		http.Error(w, "resource assessment unavailable", http.StatusInternalServerError)
		return
	}
	assessment := revision.Assessment
	assessment.Decision = store.AssessmentDecisionWarn
	assessment.Findings = []store.Finding{{Code: "moderation-review", Severity: "high", Policy: "warn", Message: request.Message}}
	assessment.AssessmentDigest = ""
	assessment, err = store.FinalizeResourceAssessment(assessment)
	if err != nil {
		http.Error(w, "assessment update invalid", http.StatusBadRequest)
		return
	}
	if err := persistModerationAssessment(fixture, assessment); err != nil {
		http.Error(w, "assessment update unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"updated":true}`))
}
