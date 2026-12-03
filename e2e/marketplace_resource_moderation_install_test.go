package e2e_test

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/admin"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	mpconfig "github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/sqlite"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/worker"
)

// spec: marketplace-resource-moderation/accept-only-the-reviewed-risks
// spec: marketplace-resource-moderation/changed-evidence-warns-again
// spec: marketplace-resource-moderation/reject-until-lifted
// spec: marketplace-resource-moderation/lift-without-forcing-allow
func TestMarketplaceResourceModerationInstall(t *testing.T) {
	t.Run("accepted_evidence_stays_scoped_and_changes_require_review", func(t *testing.T) {
		fixture := adoptedModerationFixture(t, false)
		revision := moderateAssessment(t, fixture, "behavior-source-id", "skill-one", store.AssessmentDecisionWarn, "reviewed finding")
		applyModeration(t, fixture, "behavior-source-id", "skill", "skill-one", store.ResourceModerationAccept)

		response := moderationResource(t, fixture, "behavior-source", "skill", "skill-one")
		if !response.CurrentAvailability.RiskAccepted {
			t.Fatalf("current availability did not expose the accepted review: %+v", response.CurrentAvailability)
		}
		if len(response.Assessment.Findings) != 1 || response.Assessment.Findings[0].Message != "reviewed finding" {
			t.Fatalf("accepted resource findings changed: %+v", response.Assessment.Findings)
		}
		requireModerationInstall(t, installModerationResource(t, fixture, "behavior-source", "skill", "skill-one"), "accepted mirror resource")
		requireModerationInstall(t, installModerationResource(t, fixture, "behavior-source", "collection", "behavior-bundle"), "collection with accepted member")

		moderateAssessmentForKind(t, fixture, "behavior-source-id", "command", "command-one", store.AssessmentDecisionWarn, "independent command warning")
		consumer := fixture.newConsumer(t, fixture.server.URL)
		consent := consumer.RunAM("install", "--scope", "repo", "behavior:behavior-source/collection/behavior-bundle", "--verbose")
		summary, preview, foundPreview := strings.Cut(consent.Combined, "Marketplace install preview:")
		if consent.ExitCode == 0 || !foundPreview ||
			!strings.Contains(summary, "Warning: 1 security finding") ||
			!strings.Contains(summary, "[command-one] independent command warning") ||
			strings.Contains(summary, "[skill-one] reviewed finding") ||
			!strings.Contains(preview, "reviewed finding") {
			t.Fatalf("collection consent output did not scope warnings while retaining raw evidence (exit %d):\n%s", consent.ExitCode, consent.Combined)
		}

		moderateAssessment(t, fixture, "other-source-id", "skill-one", store.AssessmentDecisionWarn, "index-only reviewed finding")
		applyModeration(t, fixture, "other-source-id", "skill", "skill-one", store.ResourceModerationAccept)
		indexOnly := moderationResource(t, fixture, "other-source", "skill", "skill-one")
		if !indexOnly.CurrentAvailability.RiskAccepted || len(indexOnly.Assessment.Findings) != 1 || indexOnly.Assessment.Findings[0].Message != "index-only reviewed finding" {
			t.Fatalf("index-only accepted findings or availability changed: %+v", indexOnly)
		}
		indexOnlyConsumer := fixture.newConsumer(t, fixture.server.URL)
		requireModerationInstall(t, indexOnlyConsumer.RunAMWithEnv(
			moderationGitTrust(t, indexOnlyConsumer, fixture.cfg.Registries[1].CAFile),
			"install", "--scope", "repo", "behavior:other-source/skill/skill-one",
		), "accepted index-only resource")

		revision.Assessment.AssessedAt = revision.Assessment.AssessedAt.Add(time.Hour)
		saveModerationAssessment(t, fixture, revision.Assessment)
		if !moderationResource(t, fixture, "behavior-source", "skill", "skill-one").CurrentAvailability.RiskAccepted {
			t.Fatal("timestamp-only assessment change invalidated the review")
		}
		requireModerationInstall(t, installModerationResource(t, fixture, "behavior-source", "skill", "skill-one"), "timestamp-only refresh")

		revision = moderateAssessment(t, fixture, "behavior-source-id", "skill-one", store.AssessmentDecisionWarn, "changed finding")
		if moderationResource(t, fixture, "behavior-source", "skill", "skill-one").CurrentAvailability.RiskAccepted {
			t.Fatal("changed security findings retained the review")
		}
		refused := installModerationResource(t, fixture, "behavior-source", "skill", "skill-one")
		if refused.ExitCode == 0 || !strings.Contains(refused.Combined, "risk acceptance") {
			t.Fatalf("changed evidence install did not request fresh consent (exit %d):\n%s", refused.ExitCode, refused.Combined)
		}

		oldDigest := string(revision.ContentDigest)
		fixture.mutateSource(t, "skills/skill-one/SKILL.md", "---\nname: skill-one\ndescription: Behavior skill\nlicense: MIT\n---\nnew reviewed content\n")
		fixture.reindex(t, fixture.cfg)
		current := moderateAssessment(t, fixture, "behavior-source-id", "skill-one", store.AssessmentDecisionWarn, "new content finding")
		if oldDigest == string(current.ContentDigest) {
			t.Fatal("content change did not publish a new revision")
		}
		latest := moderationResource(t, fixture, "behavior-source", "skill", "skill-one")
		if latest.CurrentAvailability.RiskAccepted {
			t.Fatal("changed content retained the prior review")
		}
		for _, locator := range []string{
			"behavior:behavior-source/skill/skill-one",
			fmt.Sprintf("%s/r/behavior-source/skill/skill-one/revisions/%s", fixture.server.URL, oldDigest),
		} {
			consumer := fixture.newConsumer(t, fixture.server.URL)
			result := consumer.RunAM("install", "--scope", "repo", locator)
			if result.ExitCode == 0 || !strings.Contains(result.Combined, "risk acceptance") {
				t.Fatalf("unreviewed revision %s was not refused for fresh consent (exit %d):\n%s", locator, result.ExitCode, result.Combined)
			}
		}
	})

	t.Run("rejection blocks direct and collection installs without writes", func(t *testing.T) {
		fixture := adoptedModerationFixture(t, true)
		moderateAssessment(t, fixture, "behavior-source-id", "skill-one", store.AssessmentDecisionReject, "exposed rejection")
		applyModeration(t, fixture, "behavior-source-id", "skill", "skill-one", store.ResourceModerationReject)
		response := getPublicGateResponse(t, fixture.server.URL+"/api/v1/resources/behavior-source/skill/skill-one")
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "resource unavailable") {
			t.Fatalf("operator exposure overrode resource rejection: status=%d body=%s err=%v", response.StatusCode, body, err)
		}

		for _, resource := range [][2]string{{"skill", "skill-one"}, {"collection", "behavior-bundle"}} {
			consumer := fixture.newConsumer(t, fixture.server.URL)
			consumer.MustRunAM("install", "--scope", "repo", "behavior:behavior-source/command/command-one", "--yes")
			configBefore := consumer.ReadFile("/workspace/.agents/config.yaml")
			lockBefore := consumer.ReadFile("/workspace/.agents/lock.yaml")
			outputBefore, err := pathFingerprint(filepath.Join(consumer.workspace, ".factory"))
			if err != nil {
				t.Fatal(err)
			}
			result := consumer.RunAM("install", "--scope", "repo", fmt.Sprintf("behavior:behavior-source/%s/%s", resource[0], resource[1]), "--yes")
			if result.ExitCode == 0 || !strings.Contains(strings.ToLower(result.Combined), "resource unavailable") {
				t.Fatalf("rejected %s/%s install did not report the availability refusal (exit %d):\n%s", resource[0], resource[1], result.ExitCode, result.Combined)
			}
			if got := consumer.ReadFile("/workspace/.agents/config.yaml"); got != configBefore {
				t.Fatalf("rejected install changed consumer config:\n%s", got)
			}
			if got := consumer.ReadFile("/workspace/.agents/lock.yaml"); got != lockBefore {
				t.Fatalf("rejected install changed consumer lock:\n%s", got)
			}
			outputAfter, err := pathFingerprint(filepath.Join(consumer.workspace, ".factory"))
			if err != nil || outputAfter != outputBefore {
				t.Fatalf("rejected install changed harness files: before=%s after=%s err=%v", outputBefore, outputAfter, err)
			}
		}

		sibling := fixture.newConsumer(t, fixture.server.URL)
		requireModerationInstall(t, sibling.RunAM("install", "--scope", "repo", "behavior:behavior-source/command/command-one"), "unrejected sibling")

		otherRegistry := fixture.newConsumer(t, fixture.server.URL)
		requireModerationInstall(t, otherRegistry.RunAMWithEnv(
			moderationGitTrust(t, otherRegistry, fixture.cfg.Registries[1].CAFile),
			"install", "--scope", "repo", "behavior:other-source/skill/skill-one",
		), "same-named resource in another registry ID")

		fixture.mutateSource(t, "skills/skill-one/SKILL.md", "---\nname: skill-one\ndescription: Behavior skill\nlicense: MIT\n---\nnewer rejected content\n")
		fixture.reindex(t, fixture.cfg)
		consumer := fixture.newConsumer(t, fixture.server.URL)
		refreshed := consumer.RunAM("install", "--scope", "repo", "behavior:behavior-source/skill/skill-one", "--yes")
		if refreshed.ExitCode == 0 || !strings.Contains(strings.ToLower(refreshed.Combined), "resource unavailable") {
			t.Fatalf("new revision bypassed coordinate rejection (exit %d):\n%s", refreshed.ExitCode, refreshed.Combined)
		}

		applyModeration(t, fixture, "behavior-source-id", "skill", "skill-one", store.ResourceModerationLift)
		restored := fixture.newConsumer(t, fixture.server.URL).RunAM("install", "--scope", "repo", "behavior:behavior-source/skill/skill-one", "--yes")
		requireModerationInstall(t, restored, "resource after lifting rejection")
	})

	t.Run("lifting does not override an independent policy block", func(t *testing.T) {
		fixture := adoptedModerationFixture(t, false)
		moderateAssessment(t, fixture, "behavior-source-id", "skill-one", store.AssessmentDecisionReject, "independent policy rejection")
		applyModeration(t, fixture, "behavior-source-id", "skill", "skill-one", store.ResourceModerationReject)
		applyModeration(t, fixture, "behavior-source-id", "skill", "skill-one", store.ResourceModerationLift)
		if availability := moderationResourceWithStatus(t, fixture, "behavior-source", "skill", "skill-one", http.StatusForbidden).CurrentAvailability.Availability; availability != string(mpapi.AvailabilityPolicyBlocked) {
			t.Fatalf("independent assessment policy was not retained after lift: availability=%q", availability)
		}
		result := installModerationResource(t, fixture, "behavior-source", "skill", "skill-one")
		if result.ExitCode == 0 {
			t.Fatalf("lifting moderation bypassed the independent policy block (exit %d):\n%s", result.ExitCode, result.Combined)
		}
	})

	t.Run("commit rechecks live moderation after preparation", func(t *testing.T) {
		for _, scenario := range []struct {
			name       string
			locator    string
			registryID string
		}{
			{name: "direct resource", locator: "behavior:behavior-source/skill/skill-one", registryID: "behavior-source-id"},
			{name: "collection member", locator: "behavior:behavior-source/collection/behavior-bundle", registryID: "behavior-source-id"},
			{name: "index-only resource", locator: "behavior:other-source/skill/skill-one", registryID: "other-source-id"},
		} {
			t.Run(scenario.name, func(t *testing.T) {
				fixture := adoptedModerationFixture(t, false)
				consumer := fixture.newConsumer(t, fixture.server.URL)
				consumer.WriteGlobalConfig(fmt.Sprintf("apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources: {behavior: {marketplace: %q}}\n", fixture.server.URL))
				consumer.MustRunAM("sync")
				before := snapshotModerationInstall(t, consumer)

				t.Setenv("HOME", consumer.home)
				t.Setenv("XDG_CACHE_HOME", filepath.Join(consumer.home, ".cache"))
				if scenario.registryID == "other-source-id" {
					t.Setenv("PATH", moderationGitTrust(t, consumer, fixture.cfg.Registries[1].CAFile)["PATH"])
				}
				prepared, err := prepareModerationInstall(t, fixture, consumer, scenario.locator)
				if err != nil {
					t.Fatalf("prepare install: %v", err)
				}
				applyModeration(t, fixture, scenario.registryID, "skill", "skill-one", store.ResourceModerationReject)
				_, err = commitModerationInstall(t, prepared)
				if err == nil || !strings.Contains(strings.ToLower(err.Error()), "resource unavailable") {
					t.Fatalf("commit did not return the live rejection reason: %v", err)
				}
				assertModerationInstallUnchanged(t, consumer, before)
			})
		}
	})
}

// spec: marketplace-resource-moderation/reject-until-lifted
func TestMarketplaceResourceModerationCommitSnapshot(t *testing.T) {
	t.Run("between selected checks", func(t *testing.T) {
		fixture := adoptedModerationFixture(t, false)
		consumer, before, prepared := prepareModerationCollectionInstall(t, fixture)
		leafReviews, leafCoordinates := moderationLeafFixtures(t, fixture)
		moderation, ok := fixture.meta.(store.ResourceModerationStore)
		if !ok {
			t.Fatal("temporary SQLite store has no resource moderation capability")
		}
		apiHandler := mpapi.NewServer(fixture.cfg, fixture.meta, fixture.blobs).PublicHandler()
		var mu sync.Mutex
		var checked []store.ResourceCoordinate
		var rejectErr error
		fixture.setHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				if coordinate, exact := moderationRevisionCoordinate(r.URL.Path, leafCoordinates); exact {
					mu.Lock()
					if len(checked) == 0 {
						checked = append(checked, coordinate)
					} else if coordinate != checked[0] && len(checked) == 1 {
						checked = append(checked, coordinate)
						firstReview := leafReviews[checked[0]]
						_, rejectErr = moderation.ApplyResourceModeration(context.Background(), checked[0], store.ResourceModerationReject, firstReview.ReviewToken)
					}
					mu.Unlock()
				}
			}
			apiHandler.ServeHTTP(w, r)
		}))

		_, commitErr := commitModerationInstall(t, prepared)
		mu.Lock()
		checkedLeaves := append([]store.ResourceCoordinate(nil), checked...)
		moderationErr := rejectErr
		mu.Unlock()
		if len(checkedLeaves) != 2 || checkedLeaves[0] == checkedLeaves[1] {
			t.Fatalf("expected two distinct exact leaf checks, got %v", checkedLeaves)
		}
		if moderationErr != nil {
			t.Fatalf("reject first leaf during second check: %v", moderationErr)
		}
		if commitErr == nil || !strings.Contains(commitErr.Error(), "availability changed during install validation") {
			t.Fatalf("commit did not reject the changed authority snapshot: %v", commitErr)
		}
		assertModerationInstallUnchanged(t, consumer, before)
	})

	t.Run("at publication", func(t *testing.T) {
		fixture := adoptedModerationFixture(t, false)
		consumer, before, prepared := prepareModerationCollectionInstall(t, fixture)
		leafReviews, leafCoordinates := moderationLeafFixtures(t, fixture)
		moderation, ok := fixture.meta.(store.ResourceModerationStore)
		if !ok {
			t.Fatal("temporary SQLite store has no resource moderation capability")
		}
		apiHandler := mpapi.NewServer(fixture.cfg, fixture.meta, fixture.blobs).PublicHandler()
		root := store.ResourceCoordinate{
			Marketplace: store.MarketplaceID(fixture.cfg.Instance.ID), Registry: "behavior-source-id", Kind: "collection", Name: "behavior-bundle",
		}
		rootPrefix := map[string]store.ResourceCoordinate{
			"/api/v1/resources/behavior-source-id/collection/behavior-bundle/revisions/": root,
		}
		var mu sync.Mutex
		var checkedLeaves []store.ResourceCoordinate
		checkedSet := make(map[store.ResourceCoordinate]bool)
		var rootChecks int
		var rejectErr error
		fixture.setHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				if _, exactRoot := moderationRevisionCoordinate(r.URL.Path, rootPrefix); exactRoot {
					mu.Lock()
					rootChecks++
					if rootChecks == 2 && len(checkedLeaves) > 0 {
						first := checkedLeaves[0]
						firstReview := leafReviews[first]
						_, rejectErr = moderation.ApplyResourceModeration(context.Background(), first, store.ResourceModerationReject, firstReview.ReviewToken)
					}
					mu.Unlock()
				} else if coordinate, exactLeaf := moderationRevisionCoordinate(r.URL.Path, leafCoordinates); exactLeaf {
					mu.Lock()
					if !checkedSet[coordinate] {
						checkedSet[coordinate] = true
						checkedLeaves = append(checkedLeaves, coordinate)
					}
					mu.Unlock()
				}
			}
			apiHandler.ServeHTTP(w, r)
		}))

		_, commitErr := commitModerationInstall(t, prepared)
		mu.Lock()
		gotRootChecks := rootChecks
		gotLeaves := append([]store.ResourceCoordinate(nil), checkedLeaves...)
		moderationErr := rejectErr
		mu.Unlock()
		if commitErr == nil || !strings.Contains(commitErr.Error(), "availability changed during install validation") {
			t.Fatalf("commit did not reject the changed authority snapshot at publication: %v", commitErr)
		}
		if gotRootChecks != 2 || len(gotLeaves) != len(leafCoordinates) {
			t.Fatalf("expected two root checks and a complete initial leaf sweep, got roots=%d leaves=%v", gotRootChecks, gotLeaves)
		}
		if moderationErr != nil {
			t.Fatalf("reject earlier leaf before final root response: %v", moderationErr)
		}
		assertModerationInstallUnchanged(t, consumer, before)
	})
}

func TestMarketplaceResourceModerationCatalogSnapshot(t *testing.T) {
	fixture := adoptedModerationFixture(t, false)
	meta, ok := fixture.meta.(*sqlite.Store)
	if !ok {
		t.Fatalf("temporary SQLite metadata store has type %T", fixture.meta)
	}
	review := moderationReview(t, fixture, "behavior-source-id", "skill", "skill-one")
	cfg := fixture.cfg
	cfg.CatalogProjection.Enabled = true
	interleave := &moderationCatalogInterleave{
		Store: meta, coordinate: review.Resource.Coordinate, reviewToken: review.ReviewToken,
	}
	fixture.setHandler(mpapi.NewServer(cfg, interleave, fixture.blobs).PublicHandler())

	response, err := http.Get(fixture.server.URL + "/api/v1/catalog")
	if err != nil {
		t.Fatalf("read catalog projection: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("catalog status = %d: %s", response.StatusCode, body)
	}
	var page mpapi.CatalogPage
	if err := json.NewDecoder(response.Body).Decode(&page); err != nil {
		t.Fatalf("decode catalog projection: %v", err)
	}
	interleave.mu.Lock()
	interleaveErr := interleave.err
	interleave.mu.Unlock()
	if interleaveErr != nil {
		t.Fatalf("reject skill-one before catalog page read: %v", interleaveErr)
	}
	etag := response.Header.Get("ETag")
	if etag == "" {
		t.Fatal("catalog response has no ETag")
	}
	foundBlocked := false
	for _, resource := range page.Resources {
		if resource.RegistryID == "behavior-source-id" && resource.Kind == "skill" && resource.Name == "skill-one" {
			foundBlocked = resource.Availability == mpapi.AvailabilityBlocked
			break
		}
	}
	if !foundBlocked {
		t.Fatalf("first catalog response did not project the new moderation state: %+v", page.Resources)
	}
	fixture.setHandler(mpapi.NewServer(cfg, meta, fixture.blobs).PublicHandler())

	request, err := http.NewRequest(http.MethodGet, fixture.server.URL+"/api/v1/catalog", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("If-None-Match", etag)
	conditional, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("poll catalog with ETag: %v", err)
	}
	defer conditional.Body.Close()
	if conditional.StatusCode != http.StatusNotModified {
		body, _ := io.ReadAll(conditional.Body)
		t.Fatalf("conditional catalog status = %d, want 304: %s", conditional.StatusCode, body)
	}
}

type moderatedResourceResponse struct {
	Assessment          store.ResourceAssessment `json:"assessment"`
	CurrentAvailability struct {
		Availability string `json:"availability"`
		RiskAccepted bool   `json:"risk_accepted"`
	} `json:"current_availability"`
}

func adoptedModerationFixture(t *testing.T, expose bool) *marketplaceBehaviorFixture {
	t.Helper()
	fixture := newMarketplaceBehaviorFixture(t, marketplaceBehaviorFiles("moderation fixture", true))
	gitServer := newGitHTTPServer(t, fixture.env.repos)
	t.Cleanup(gitServer.Close)
	tlsServer := httptest.NewTLSServer(gitServer.Config.Handler)
	t.Cleanup(tlsServer.Close)
	caFile := filepath.Join(t.TempDir(), "git-ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsServer.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	origin := strings.TrimRight(tlsServer.URL, "/") + "/" + filepath.Base(strings.TrimPrefix(fixture.bareURL, "file://"))
	cfg := fixture.cfg
	cfg.Management.Mode = "database"
	cfg.Management.AllowedOrigins = []string{tlsServer.URL}
	cfg.Management.Profiles = map[string]mpconfig.CredentialProfile{
		"moderation-source": {AllowedOrigins: []string{tlsServer.URL}, CAFile: caFile},
	}
	cfg.Registries[0].Origin = origin
	cfg.Registries[0].CAFile = caFile
	other := cfg.Registries[0]
	other.ID = "other-source-id"
	other.Slug = "other-source"
	other.Acquisition = string(store.AcquisitionIndexOnly)
	other.Roots = []mpconfig.RegistryRoot{{Path: "skills", SourceHarness: "claude"}}
	cfg.Registries = append(cfg.Registries, other)
	if expose {
		cfg.Policy.RejectedResources = "expose"
	}
	adoption := cfg
	_, err := (admin.Service{Metadata: fixture.meta, Deployment: adoption.Management}).AdoptMaintenance(context.Background(), adoption, fixture.blobs, admin.AdoptionRequest{
		Actor: store.ManagedActor{Issuer: "e2e", Subject: "operator"}, Reason: "review fixture", RequestID: "moderation-adopt", IdempotencyKey: "moderation-adopt",
	})
	if err != nil {
		t.Fatalf("adopt temporary SQLite Marketplace: %v", err)
	}
	for _, registry := range cfg.Registries {
		if err := worker.Reindex(context.Background(), worker.Deps{Config: cfg, MetadataStore: fixture.meta, BlobStore: fixture.blobs}, cfg, registry.Slug); err != nil {
			t.Fatalf("managed reindex of %s: %v", registry.Slug, err)
		}
	}
	fixture.cfg = cfg
	fixture.setHandler(mpapi.NewServer(cfg, fixture.meta, fixture.blobs).PublicHandler())
	return fixture
}

func moderateAssessment(t *testing.T, fixture *marketplaceBehaviorFixture, registryID, name string, decision store.AssessmentDecision, message string) store.AssessedResourceRevision {
	return moderateAssessmentForKind(t, fixture, registryID, "skill", name, decision, message)
}

func moderateAssessmentForKind(t *testing.T, fixture *marketplaceBehaviorFixture, registryID, kind, name string, decision store.AssessmentDecision, message string) store.AssessedResourceRevision {
	t.Helper()
	coordinate := store.ResourceCoordinate{Marketplace: store.MarketplaceID(fixture.cfg.Instance.ID), Registry: store.RegistryID(registryID), Kind: kind, Name: name}
	revision, err := fixture.meta.GetLatestResourceRevision(context.Background(), coordinate)
	if err != nil {
		t.Fatalf("read current assessment for %s: %v", name, err)
	}
	assessment := revision.Assessment
	assessment.Decision = decision
	outcome := "warn"
	if decision == store.AssessmentDecisionReject {
		outcome = "reject"
	}
	assessment.Findings = []store.Finding{{Code: "moderation-review", Severity: "high", Policy: outcome, Message: message}}
	assessment.AssessmentDigest = ""
	assessment, err = store.FinalizeResourceAssessment(assessment)
	if err != nil {
		t.Fatalf("finalize assessment for %s: %v", name, err)
	}
	saveModerationAssessment(t, fixture, assessment)
	revision, err = fixture.meta.GetLatestResourceRevision(context.Background(), coordinate)
	if err != nil {
		t.Fatalf("read updated assessment for %s: %v", name, err)
	}
	return revision
}

func saveModerationAssessment(t *testing.T, fixture *marketplaceBehaviorFixture, assessment store.ResourceAssessment) {
	t.Helper()
	if err := persistModerationAssessment(fixture, assessment); err != nil {
		t.Fatalf("store moderation assessment: %v", err)
	}
}

func persistModerationAssessment(fixture *marketplaceBehaviorFixture, assessment store.ResourceAssessment) error {
	if err := fixture.meta.PutResourceAssessment(context.Background(), assessment); err != nil {
		return err
	}
	if err := fixture.meta.SetCurrentResourceAssessment(context.Background(), assessment); err != nil {
		return err
	}
	if _, err := (admin.Service{Metadata: fixture.meta, Deployment: fixture.cfg.Management}).AdoptMaintenance(context.Background(), fixture.cfg, fixture.blobs, admin.AdoptionRequest{
		Actor: store.ManagedActor{Issuer: "e2e", Subject: "operator"}, Reason: "review fixture", RequestID: "moderation-adopt", IdempotencyKey: "moderation-adopt",
	}); err != nil {
		return err
	}
	return nil
}

func applyModeration(t *testing.T, fixture *marketplaceBehaviorFixture, registryID, kind, name string, action store.ResourceModerationAction) {
	t.Helper()
	moderation, ok := fixture.meta.(store.ResourceModerationStore)
	if !ok {
		t.Fatal("temporary SQLite store has no resource moderation capability")
	}
	review := moderationReview(t, fixture, registryID, kind, name)
	if _, err := moderation.ApplyResourceModeration(context.Background(), review.Resource.Coordinate, action, review.ReviewToken); err != nil {
		t.Fatalf("apply %s moderation to %s/%s: %v", action, kind, name, err)
	}
}

func prepareModerationCollectionInstall(t *testing.T, fixture *marketplaceBehaviorFixture) (*Env, moderationInstallSnapshot, *pipeline.PreparedMarketplaceInstall) {
	t.Helper()
	consumer := fixture.newConsumer(t, fixture.server.URL)
	consumer.WriteGlobalConfig(fmt.Sprintf("apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources: {behavior: {marketplace: %q}}\n", fixture.server.URL))
	consumer.MustRunAM("sync")
	before := snapshotModerationInstall(t, consumer)
	t.Setenv("HOME", consumer.home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(consumer.home, ".cache"))
	prepared, err := prepareModerationInstall(t, fixture, consumer, "behavior:behavior-source/collection/behavior-bundle")
	if err != nil {
		t.Fatalf("prepare mirror collection: %v", err)
	}
	return consumer, before, prepared
}

func moderationLeafFixtures(t *testing.T, fixture *marketplaceBehaviorFixture) (map[store.ResourceCoordinate]store.ResourceModerationReview, map[string]store.ResourceCoordinate) {
	t.Helper()
	registryID := store.RegistryID("behavior-source-id")
	marketplaceID := store.MarketplaceID(fixture.cfg.Instance.ID)
	reviews := make(map[store.ResourceCoordinate]store.ResourceModerationReview)
	coordinates := make(map[string]store.ResourceCoordinate)
	for _, leaf := range []struct{ kind, name string }{{"skill", "skill-one"}, {"command", "command-one"}} {
		coordinate := store.ResourceCoordinate{Marketplace: marketplaceID, Registry: registryID, Kind: leaf.kind, Name: leaf.name}
		reviews[coordinate] = moderationReview(t, fixture, string(registryID), leaf.kind, leaf.name)
		prefix := fmt.Sprintf("/api/v1/resources/%s/%s/%s/revisions/", registryID, leaf.kind, leaf.name)
		coordinates[prefix] = coordinate
	}
	return reviews, coordinates
}

func moderationRevisionCoordinate(path string, coordinates map[string]store.ResourceCoordinate) (store.ResourceCoordinate, bool) {
	for prefix, coordinate := range coordinates {
		digest := strings.TrimPrefix(path, prefix)
		if digest != path && digest != "" && !strings.Contains(digest, "/") {
			return coordinate, true
		}
	}
	return store.ResourceCoordinate{}, false
}

func moderationReview(t *testing.T, fixture *marketplaceBehaviorFixture, registryID, kind, name string) store.ResourceModerationReview {
	t.Helper()
	moderation, ok := fixture.meta.(store.ResourceModerationStore)
	if !ok {
		t.Fatal("temporary SQLite store has no resource moderation capability")
	}
	reviews, err := moderation.ListCurrentResourceModeration(context.Background(), store.MarketplaceID(fixture.cfg.Instance.ID), store.RegistryID(registryID))
	if err != nil {
		t.Fatalf("read moderation review: %v", err)
	}
	for _, review := range reviews {
		if review.Resource.Coordinate.Kind == kind && review.Resource.Coordinate.Name == name {
			return review
		}
	}
	t.Fatalf("moderation review for %s/%s not found", kind, name)
	return store.ResourceModerationReview{}
}

type moderationCatalogInterleave struct {
	*sqlite.Store
	coordinate  store.ResourceCoordinate
	reviewToken string
	once        sync.Once
	mu          sync.Mutex
	err         error
}

func (s *moderationCatalogInterleave) ReadCatalogProjectionPage(ctx context.Context, req store.CatalogProjectionPageRequest) (store.CatalogProjectionPage, error) {
	s.once.Do(func() {
		_, err := s.Store.ApplyResourceModeration(ctx, s.coordinate, store.ResourceModerationReject, s.reviewToken)
		s.mu.Lock()
		s.err = err
		s.mu.Unlock()
	})
	return s.Store.ReadCatalogProjectionPage(ctx, req)
}

type moderationInstallSnapshot struct {
	config []byte
	lock   []byte
	output string
}

func snapshotModerationInstall(t *testing.T, consumer *Env) moderationInstallSnapshot {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(consumer.home, ".factory"), 0o755); err != nil {
		t.Fatal(err)
	}
	config, err := os.ReadFile(filepath.Join(consumer.home, ".agents", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	lock, err := os.ReadFile(filepath.Join(consumer.home, ".agents", "lock.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	output, err := pathFingerprint(filepath.Join(consumer.home, ".factory"))
	if err != nil {
		t.Fatal(err)
	}
	return moderationInstallSnapshot{config: config, lock: lock, output: output}
}

func assertModerationInstallUnchanged(t *testing.T, consumer *Env, before moderationInstallSnapshot) {
	t.Helper()
	config, err := os.ReadFile(filepath.Join(consumer.home, ".agents", "config.yaml"))
	if err != nil || string(config) != string(before.config) {
		t.Fatalf("commit refusal changed user config: %v\n%s", err, config)
	}
	lock, err := os.ReadFile(filepath.Join(consumer.home, ".agents", "lock.yaml"))
	if err != nil || string(lock) != string(before.lock) {
		t.Fatalf("commit refusal changed the lock: %v\n%s", err, lock)
	}
	output, err := pathFingerprint(filepath.Join(consumer.home, ".factory"))
	if err != nil || output != before.output {
		t.Fatalf("commit refusal changed harness files: before=%q after=%q err=%v", before.output, output, err)
	}
}

func moderationResource(t *testing.T, fixture *marketplaceBehaviorFixture, registry, kind, name string) moderatedResourceResponse {
	return moderationResourceWithStatus(t, fixture, registry, kind, name, http.StatusOK)
}

func moderationResourceWithStatus(t *testing.T, fixture *marketplaceBehaviorFixture, registry, kind, name string, status int) moderatedResourceResponse {
	t.Helper()
	response, err := http.Get(fixture.server.URL + "/api/v1/resources/" + registry + "/" + kind + "/" + name)
	if err != nil {
		t.Fatalf("read public resource: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != status {
		t.Fatalf("public resource status = %d", response.StatusCode)
	}
	var resource moderatedResourceResponse
	if err := json.NewDecoder(response.Body).Decode(&resource); err != nil {
		t.Fatalf("decode public resource: %v", err)
	}
	return resource
}

func installModerationResource(t *testing.T, fixture *marketplaceBehaviorFixture, registry, kind, name string) ExecResult {
	t.Helper()
	consumer := fixture.newConsumer(t, fixture.server.URL)
	args := []string{"install", "--scope", "repo", fmt.Sprintf("behavior:%s/%s/%s", registry, kind, name)}
	return consumer.RunAM(args...)
}

func requireModerationInstall(t *testing.T, result ExecResult, target string) {
	t.Helper()
	if result.ExitCode != 0 {
		t.Fatalf("%s failed (exit %d):\n%s", target, result.ExitCode, result.Combined)
	}
}

func moderationGitTrust(t *testing.T, consumer *Env, caFile string) map[string]string {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("locate Git for test-process CA trust: %v", err)
	}
	wrapperDir := t.TempDir()
	wrapper := "#!/bin/sh\nexec " + shellQuote(gitPath) + " -c " + shellQuote("http.sslCAInfo="+caFile) + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(wrapperDir, "git"), []byte(wrapper), 0o755); err != nil {
		t.Fatalf("write test-process Git trust wrapper: %v", err)
	}
	return map[string]string{"PATH": wrapperDir + string(os.PathListSeparator) + consumer.path}
}

func prepareModerationInstall(t *testing.T, fixture *marketplaceBehaviorFixture, consumer *Env, locator string) (*pipeline.PreparedMarketplaceInstall, error) {
	t.Helper()
	return pipeline.PrepareMarketplaceInstall(context.Background(), pipeline.InstallOptions{
		Args:     []string{locator},
		RepoRoot: consumer.workspace,
		Scope:    pipeline.ScopeUser,
	})
}

func commitModerationInstall(t *testing.T, prepared *pipeline.PreparedMarketplaceInstall) (*pipeline.InstallResult, error) {
	t.Helper()
	return pipeline.CommitPreparedMarketplaceInstall(context.Background(), prepared)
}
