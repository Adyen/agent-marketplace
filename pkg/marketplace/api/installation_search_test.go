package api

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/fsblob"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/sqlite"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

type adoptionSearchResult struct {
	Items []struct {
		RegistryID        string `json:"registry_id"`
		Kind              string `json:"kind"`
		Name              string `json:"name"`
		InstallationCount *int64 `json:"installation_count"`
	} `json:"items"`
	Total int `json:"total"`
}

func adoptionSearchFixture(t *testing.T, samples []inventoryMetricSample) (*httptest.Server, *metricsFixture) {
	t.Helper()
	public, fixture, _, _ := adoptionSearchSetup(t, samples, true)
	return public, fixture
}

func adoptionSearchSetup(t *testing.T, samples []inventoryMetricSample, seed ...bool) (*httptest.Server, *metricsFixture, *Server, *sqlite.Store) {
	t.Helper()
	ctx := context.Background()

	meta := sqlite.New(":memory:")
	if err := meta.Open(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = meta.Close() })

	if err := meta.PutMarketplace(ctx, store.Marketplace{ID: "mp", Name: "Marketplace"}); err != nil {
		t.Fatal(err)
	}
	registries := []store.Registry{
		{ID: "rA", Slug: "rA", Listed: true, Acquisition: store.AcquisitionMirror, Origins: []string{"https://example.test/team/alpha.git"}},
		{ID: "rB", Slug: "rB", Listed: true, Acquisition: store.AcquisitionMirror, Origins: []string{"https://example.test/team/beta.git"}},
		{ID: "rL", Slug: "rL", Listed: true, Acquisition: store.AcquisitionMirror, Origins: []string{"file:///srv/private-registry"}},
	}
	for _, registry := range registries {
		if err := meta.PutRegistry(ctx, registry); err != nil {
			t.Fatal(err)
		}
	}
	resources := []struct{ registry, name string }{
		{"rA", "alpha"},
		{"rA", "preview"},
		{"rB", "beta"},
		{"rB", "zulu"},
		{"rB", "preview-extra"},
		{"rL", "local-only"},
	}
	for i, resource := range resources {
		publishAssessedTestRevision(ctx, t, meta, store.ResourceRevision{
			Coordinate:    store.ResourceCoordinate{Marketplace: "mp", Registry: store.RegistryID(resource.registry), Kind: KindSkill, Name: resource.name},
			ContentDigest: store.RevisionDigest(digestOf(fmt.Sprintf("%x", i))),
			ArchiveDigest: store.ArchiveDigest(digestOf(fmt.Sprintf("%x", i+6))),
		}, store.AssessmentDecisionAllow, store.RevisionDigest(digestOf("d")), strings.Repeat("e", 40))
	}

	fixture := newMetricsFixture(t, func() string { return prometheusVector(samples, adoptionFixedNow) })
	cfg := config.Config{
		Instance:            config.Instance{ID: "mp", Name: "Marketplace", CanonicalURL: "https://example.com"},
		Listen:              "127.0.0.1:0",
		OperationsListen:    "127.0.0.1:0",
		InstallationMetrics: config.InstallationMetrics{URL: fixture.server.URL},
	}
	server := NewServer(cfg, meta, fsblob.New(t.TempDir()))
	server.installations.now = func() time.Time { return adoptionFixedNow }
	if len(seed) > 0 && seed[0] {
		registries, err := server.registryIndex(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = server.installations.refresh(ctx, registries)
	}
	public := httptest.NewServer(server.PublicHandler())
	t.Cleanup(public.Close)
	return public, fixture, server, meta
}

func adoptionSearchSamples() []inventoryMetricSample {
	validUntil := float64(adoptionFixedNow.Add(-time.Hour).UnixMicro())
	samples := []inventoryMetricSample{
		aggregateResponseSample("fresh", 9, nil),
		aggregateResponseSample("valid_until", validUntil, nil),
	}
	for _, entry := range []struct {
		registry string
		name     string
		count    float64
	}{
		{"rA", "alpha", 1},
		{"rA", "preview", 2},
		{"rB", "beta", 3},
		{"rB", "zulu", 3},
		{"rB", "preview-extra", 9},
	} {
		samples = append(samples, aggregateResponseSample("count", entry.count, map[string]string{
			"am_registry":   entry.registry,
			"resource_kind": "skill",
			"resource_name": entry.name,
		}))
	}
	return samples
}

func getSearch(t *testing.T, base, query string) (adoptionSearchResult, string) {
	t.Helper()
	resp, err := http.Get(base + "/api/v1/search" + query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	body := string(raw)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("search %q status = %d: %s", query, resp.StatusCode, body)
	}
	var result adoptionSearchResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode search: %v", err)
	}
	return result, body
}

func searchNames(result adoptionSearchResult) []string {
	names := make([]string, 0, len(result.Items))
	for _, item := range result.Items {
		names = append(names, item.Name)
	}
	return names
}

// spec: marketplace-api/popularity-applies-before-pagination-with-relevant-search-matches
func TestSearchInstallationsTextRelevancePrecedesAdoption(t *testing.T) {
	public, _ := adoptionSearchFixture(t, adoptionSearchSamples())

	result, _ := getSearch(t, public.URL, "?sort=installations&q=preview")
	want := []string{"preview", "preview-extra"}
	if !slices.Equal(searchNames(result), want) {
		t.Fatalf("text search order = %v, want %v (relevance before count)", searchNames(result), want)
	}
}

// spec: marketplace-api/metrics-configuration-and-requests-preserve-the-server-boundary
func TestSearchInstallationsResponseExcludesCredentialAndIDs(t *testing.T) {
	public, fixture, server, _ := adoptionSearchSetup(t, adoptionSearchSamples(), false)
	server.installations.tokenEnv = "MARKETPLACE_METRICS_TEST_SEARCH"
	t.Setenv("MARKETPLACE_METRICS_TEST_SEARCH", "search-secret-token")
	registries, err := server.registryIndex(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.installations.refresh(context.Background(), registries); err != nil {
		t.Fatalf("refresh() error = %v", err)
	}

	result, body := getSearch(t, public.URL, "?sort=installations")
	if len(result.Items) == 0 {
		t.Fatal("search returned no items")
	}
	if got := (<-fixture.requests).Auth; got != "Bearer search-secret-token" {
		t.Fatalf("metrics request authorization = %q, want configured bearer", got)
	}
	for _, leaked := range []string{"search-secret-token", "install-"} {
		if strings.Contains(body, leaked) {
			t.Fatalf("public search response leaked %q: %s", leaked, body)
		}
	}
}

// spec: marketplace-api/existing-clients-and-invalid-sorting-remain-predictable
func TestSearchRejectsUnsupportedSort(t *testing.T) {
	public, fixture, _, _ := adoptionSearchSetup(t, adoptionSearchSamples())

	resp, err := http.Get(public.URL + "/api/v1/search?sort=popularity")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("sort=popularity status = %d, want 400", resp.StatusCode)
	}
	if hits := fixture.hits.Load(); hits != 0 {
		t.Fatalf("invalid sort still contacted metrics backend %d times", hits)
	}
}

// spec: marketplace-api/metrics-unavailable-does-not-break-resource-discovery
func TestSearchInstallationsFallsBackWithoutCounts(t *testing.T) {
	public, fixture, _, _ := adoptionSearchSetup(t, adoptionSearchSamples())
	fixture.handler.Store(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})

	result, body := getSearch(t, public.URL, "?sort=installations")
	want := []string{"alpha", "preview", "beta", "preview-extra", "zulu", "local-only"}
	if !slices.Equal(searchNames(result), want) {
		t.Fatalf("fallback order = %v, want legacy %v", searchNames(result), want)
	}
	if strings.Contains(body, "installation_count") {
		t.Fatalf("failed metrics still emitted counts: %s", body)
	}
	if hits := fixture.hits.Load(); hits != 0 {
		t.Fatalf("search issued telemetry I/O for missing counts: hits = %d", hits)
	}
}

// spec: marketplace-api/invalid-hosted-identity-preserves-safe-omission
func TestSearchInstallationsFallsBackForInvalidSourceIdentity(t *testing.T) {
	public, fixture := adoptionSearchFixture(t, []inventoryMetricSample{
		aggregateResponseSample("invalid", 1, nil),
	})
	result, body := getSearch(t, public.URL, "?sort=installations")
	want := []string{"alpha", "preview", "beta", "preview-extra", "zulu", "local-only"}
	if !slices.Equal(searchNames(result), want) {
		t.Fatalf("fallback order = %v, want legacy %v", searchNames(result), want)
	}
	if strings.Contains(body, "installation_count") {
		t.Fatalf("invalid metrics still emitted counts: %s", body)
	}
	if hits := fixture.hits.Load(); hits != adoptionRefreshRequests {
		t.Fatalf("metrics backend hits = %d, want %d", hits, adoptionRefreshRequests)
	}
}
