package api

import (
	"context"
	"encoding/json"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/fsblob"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/sqlite"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// spec: marketplace-catalog-performance/publication-between-pages-preserves-stateless-continuation
func TestCatalogProjectionMovingScanUsesOnlyStatelessCursor(t *testing.T) {
	ctx := context.Background()
	meta := sqlite.New(":memory:")
	if err := meta.Open(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = meta.Close() })
	seedCatalog(t, ctx, meta, []string{KindCommand, KindSkill, KindSubagent})
	handler := NewServer(config.Config{
		Instance:          config.Instance{ID: "mp"},
		CatalogProjection: config.CatalogProjection{Enabled: true},
	}, meta, fsblob.New(t.TempDir())).PublicHandler()

	first := httptest.NewRecorder()
	handler.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/api/v1/catalog?limit=1", nil))
	var initial CatalogPage
	if first.Code != http.StatusOK || json.Unmarshal(first.Body.Bytes(), &initial) != nil || len(initial.Resources) != 1 || initial.Resources[0].Name != KindCommand {
		t.Fatalf("first moving page = %d/%s", first.Code, first.Body.String())
	}

	const nextCommit = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	manifest := store.RevisionDigest("sha256:" + strings.Repeat("f", 64))
	if err := meta.PutRegistryOccurrence(ctx, store.RegistryOccurrence{
		RegistryID: "src", Ref: "main", Commit: nextCommit, RegistryRevisionManifestDigest: manifest,
		Acquisition: store.AcquisitionMirror, SourceOrigin: "https://git.example/internal/resources.git", OccurredAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	// The new registry head removes command and subagent. At that same head,
	// hook is added and skill receives a new revision; hook is reassessed as
	// blocked. None of these state changes depend on retained HTTP scan state.
	for _, change := range []struct {
		kind     string
		name     string
		digest   string
		decision store.AssessmentDecision
	}{
		{kind: KindHook, name: KindHook, digest: "d", decision: store.AssessmentDecisionReject},
		{kind: KindSkill, name: KindSkill, digest: "f", decision: store.AssessmentDecisionAllow},
	} {
		revision := store.ResourceRevision{
			Coordinate:    store.ResourceCoordinate{Marketplace: "mp", Registry: "src", Kind: change.kind, Name: change.name},
			ContentDigest: store.RevisionDigest("sha256:" + strings.Repeat(change.digest, 64)),
		}
		if err := meta.PutResourceRevision(ctx, revision); err != nil {
			t.Fatal(err)
		}
		if err := meta.PutResourceOccurrence(ctx, store.ResourceOccurrence{Coordinate: revision.Coordinate, ContentDigest: revision.ContentDigest, Commit: nextCommit, ManifestDigest: manifest}); err != nil {
			t.Fatal(err)
		}
		assessment := testRevisionAssessment(t, revision, change.decision)
		if err := meta.PutResourceAssessment(ctx, assessment); err != nil {
			t.Fatal(err)
		}
		if err := meta.SetCurrentResourceAssessment(ctx, assessment); err != nil {
			t.Fatal(err)
		}
	}
	if err := meta.SetRegistryHead(ctx, "src", nextCommit, strings.Repeat("a", 40)); err != nil {
		t.Fatal(err)
	}

	continuation := httptest.NewRecorder()
	handler.ServeHTTP(continuation, httptest.NewRequest(http.MethodGet, "/api/v1/catalog?after="+string(initial.NextCursor), nil))
	var moved CatalogPage
	if continuation.Code != http.StatusOK || json.Unmarshal(continuation.Body.Bytes(), &moved) != nil {
		t.Fatalf("moving continuation = %d/%s", continuation.Code, continuation.Body.String())
	}
	if moved.CatalogVersion == initial.CatalogVersion || !moved.Complete || strings.Join(catalogNames(moved.Resources), ",") != "hook,skill" ||
		catalogAvailability(moved.Resources, KindHook) != AvailabilityBlocked ||
		catalogRevision(moved.Resources, KindSkill) != "sha256:"+strings.Repeat("f", 64) {
		t.Fatalf("moving continuation = %+v", moved)
	}
	fresh := httptest.NewRecorder()
	handler.ServeHTTP(fresh, httptest.NewRequest(http.MethodGet, "/api/v1/catalog", nil))
	var current CatalogPage
	if fresh.Code != http.StatusOK || json.Unmarshal(fresh.Body.Bytes(), &current) != nil || strings.Join(catalogNames(current.Resources), ",") != "hook,skill" {
		t.Fatalf("fresh scan after removal = %d/%s", fresh.Code, fresh.Body.String())
	}
}

func seedCatalog(t *testing.T, ctx context.Context, meta store.MetadataStore, kinds []string) {
	t.Helper()
	const (
		marketplace = store.MarketplaceID("mp")
		registry    = store.RegistryID("src")
		commit      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	)
	if err := meta.PutMarketplace(ctx, store.Marketplace{ID: marketplace, Name: "Marketplace", CanonicalURL: "https://marketplace.test"}); err != nil {
		t.Fatal(err)
	}
	if err := meta.PutRegistry(ctx, store.Registry{ID: registry, Slug: "source", Ref: "main", Listed: true, Acquisition: store.AcquisitionMirror}); err != nil {
		t.Fatal(err)
	}
	manifest := store.RevisionDigest("sha256:" + strings.Repeat("f", 64))
	if err := meta.PutRegistryOccurrence(ctx, store.RegistryOccurrence{RegistryID: registry, Ref: "main", Commit: commit, RegistryRevisionManifestDigest: manifest, Acquisition: store.AcquisitionMirror, SourceOrigin: "https://git.example/internal/resources.git?token=redact", OccurredAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	revisions := make(map[string]store.ResourceRevision, len(kinds))
	for index, kind := range kinds {
		name := kind
		revision := store.ResourceRevision{
			Coordinate:    store.ResourceCoordinate{Marketplace: marketplace, Registry: registry, Kind: kind, Name: name},
			ContentDigest: store.RevisionDigest("sha256:" + strings.Repeat(string(rune('a'+index)), 64)),
			Description:   kind + " description",
			License:       "MIT",
		}
		if err := meta.PutResourceRevision(ctx, revision); err != nil {
			t.Fatal(err)
		}
		if err := meta.PutResourceOccurrence(ctx, store.ResourceOccurrence{
			Coordinate: revision.Coordinate, ContentDigest: revision.ContentDigest, Commit: commit, ManifestDigest: manifest,
			SourcePath: "resources/" + kind + ".yaml",
		}); err != nil {
			t.Fatal(err)
		}
		assessment := testRevisionAssessment(t, revision, store.AssessmentDecisionAllow)
		if err := meta.PutResourceAssessment(ctx, assessment); err != nil {
			t.Fatal(err)
		}
		if err := meta.SetCurrentResourceAssessment(ctx, assessment); err != nil {
			t.Fatal(err)
		}
		revisions[kind] = revision
	}
	if collection, ok := revisions[KindCollection]; ok {
		skill, hasSkill := revisions[KindSkill]
		if !hasSkill {
			t.Fatal("catalog collection fixture requires a skill")
		}
		missing := store.ResourceCoordinate{Marketplace: marketplace, Registry: registry, Kind: KindCollection, Name: "missing-member"}
		missingInclude := store.ResourceCoordinate{Marketplace: marketplace, Registry: registry, Kind: KindCollection, Name: "missing-include"}
		if err := meta.PutCollectionRevision(ctx, store.CollectionRevision{
			ID: collection.ContentDigest.String(), RegistryID: registry, ManifestDigest: collection.ContentDigest,
			Members:  []store.ResourceCoordinate{skill.Coordinate, collection.Coordinate, missing},
			Includes: []store.ResourceCoordinate{collection.Coordinate, missingInclude},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := meta.SetRegistryHead(ctx, registry, commit, ""); err != nil {
		t.Fatal(err)
	}
}

func assertCatalogHeaders(t *testing.T, response *httptest.ResponseRecorder) {
	t.Helper()
	if response.Header().Get("Cache-Control") != "no-cache" || !strings.HasPrefix(response.Header().Get("ETag"), `"catalog-`) || !strings.HasSuffix(response.Header().Get("ETag"), `"`) {
		t.Fatalf("catalog headers = %v", response.Header())
	}
	if response.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("catalog content type = %q", response.Header().Get("Content-Type"))
	}
}

func catalogNames(resources []CatalogResource) []string {
	names := make([]string, 0, len(resources))
	for _, resource := range resources {
		names = append(names, resource.Name)
	}
	return names
}

func catalogAvailability(resources []CatalogResource, name string) Availability {
	for _, resource := range resources {
		if resource.Name == name {
			return resource.Availability
		}
	}
	return ""
}

func catalogRevision(resources []CatalogResource, name string) string {
	for _, resource := range resources {
		if resource.Name == name {
			return resource.Revision
		}
	}
	return ""
}
