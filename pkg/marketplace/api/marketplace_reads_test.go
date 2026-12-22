package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

func assertReadStatus(t *testing.T, handler http.Handler, path string, status int) *httptest.ResponseRecorder {
	t.Helper()
	out := readRequest(handler, path)
	if out.Code != status {
		t.Fatalf("GET %s: %d, want %d: %.512s", path, out.Code, status, out.Body)
	}
	return out
}

// spec: marketplace-catalog-performance/shared-and-late-owners-cannot-escape-validation
func TestMarketplaceReadManifestOwners(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			f := openMarketplaceReads(t, backend, 520)
			s := NewServer(f.cfg, f.meta, f.blobs)
			path := "/api/v1/manifests/" + f.payload
			var batches [][]any
			f.sql.fail = func(_ context.Context, query string, args []any) error {
				if strings.Contains(query, "WHERE rr.marketplace_id=$1 AND rr.content_digest") {
					batches = append(batches, args[1:])
				}
				return nil
			}
			assertReadStatus(t, s.PublicHandler(), path, http.StatusOK)
			if got := f.sql.owners.Load(); got != 3 {
				t.Errorf("owner SQL queries = %d, want one manifest read and two resource batches", got)
			} else {
				seen := make(map[any]bool)
				for _, batch := range batches {
					if len(batch) > 500 {
						t.Errorf("owner batch size = %d, want at most 500", len(batch))
					}
					for _, digest := range batch {
						if seen[digest] {
							t.Errorf("repeated owner lookup for %v", digest)
						}
						seen[digest] = true
					}
				}
				if len(seen) != 521 || !seen[store.RevisionDigest(f.payload)] || !seen[f.digests[519]] {
					t.Errorf("owner lookup did not cover 520 distinct resources plus the manifest")
				}
			}
			f.sql.owners.Store(0)
			f.sql.fail = func(_ context.Context, query string, _ []any) error {
				if strings.Contains(query, "WHERE rr.marketplace_id=$1 AND rr.content_digest") && f.sql.owners.Load() == 3 {
					return errors.New("late fixture read failed")
				}
				return nil
			}
			assertReadStatus(t, s.PublicHandler(), path, http.StatusInternalServerError)
			f.sql.fail = nil

			// The published digest is shared; an exact revocation of just one
			// owner must override the available owner with the same content.
			f.cfg.Revocations.Revisions = []string{"reads-fixture/fixture-reg/skill/z-shared-owner@" + string(f.digests[519])}
			assertReadStatus(t, NewServer(f.cfg, f.meta, f.blobs).PublicHandler(), path, http.StatusGone)

			col, err := hccartifact.CollectionFromIR(ir.NewCollection("defaults", "1.0.0", "Fixture collection",
				[]ir.CollectionMember{{Kind: ir.KindSkill, Name: "skill-0000"}}, nil, nil, ir.SourceRef{}))
			if err != nil {
				t.Fatal(err)
			}
			payload, digest, err := hccartifact.EncodeCollectionManifest(col)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.blobs.Put(context.Background(), store.ArchiveDigest(digest), payload); err != nil {
				t.Fatal(err)
			}
			rev := f.seedResource(t, f.reg, f.commit, KindCollection, "defaults", store.RevisionDigest(digest), "", true)
			colPath := "/api/v1/manifests/" + digest
			start := f.sql.owners.Load()
			assertReadStatus(t, s.PublicHandler(), colPath, http.StatusOK)
			if got := f.sql.owners.Load() - start; got != 1 {
				t.Errorf("collection owner reads = %d, want one independent digest check", got)
			}
			f.assess(t, rev, store.AssessmentDecisionReject)
			assertReadStatus(t, s.PublicHandler(), colPath, http.StatusForbidden)
		})
	}
}

func (f marketplaceReadsFixture) corruptFindings(t *testing.T, digest store.RevisionDigest) {
	t.Helper()
	if _, err := f.db.ExecContext(context.Background(),
		"UPDATE resource_assessments SET findings=$1 WHERE content_digest=$2", "{", digest); err != nil {
		t.Fatal(err)
	}
}

// spec: marketplace-catalog-performance/unknown-dependents-remain-distinct-from-empty-prerequisites
func TestMarketplaceReadRelationCandidates(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			f := openMarketplaceReads(t, backend, 50)
			path := "/api/v1/resources/fixture/skill/skill-0000"
			mp := store.MarketplaceID(f.cfg.Instance.ID)
			const hiddenUnknowns = 12
			for i := range hiddenUnknowns {
				name := fmt.Sprintf("unassessed-%02d", i)
				f.seedResource(t, f.reg, f.commit, KindSkill, name, store.RevisionDigest(readDigest(name)), "", false)
			}
			f.seedResource(t, f.reg, f.commit, KindSkill, "wrong-root", store.RevisionDigest(readDigest("wrong-root")),
				`[{"kind":"skill","name":"skill-0000","registry":"fixture-reg","path":"wrong"}]`, true)
			f.seedResource(t, f.reg, f.commit, KindSkill, "spaced-empty", store.RevisionDigest(readDigest("spaced-empty")), " [ \n\t\r ] ", true)
			allies, hidden := f.reg, f.reg
			allies.ID, allies.Slug = "allies-reg", "allies"
			hidden.ID, hidden.Slug, hidden.Listed = "hidden-reg", "hidden", false
			otherCommit := strings.Repeat("b", 40)
			f.seedRegistry(t, allies, otherCommit)
			f.seedRegistry(t, hidden, otherCommit)
			f.seedResource(t, allies, otherCommit, KindSkill, "parent", store.RevisionDigest(readDigest("allies-parent")),
				`[{"kind":"skill","name":"skill-0000","registry":"fixture-reg","path":"team"},{"kind":"skill","name":"skill-0000","registry":"fixture"}]`, true)
			f.seedResource(t, hidden, otherCommit, KindSkill, "unlisted", store.RevisionDigest(readDigest("unlisted")), "", true)
			candidates, err := f.meta.ListCurrentRequirementCandidates(context.Background(), mp, f.reg.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(candidates) != 14+hiddenUnknowns {
				t.Errorf("transferred candidates = %d, want 13 dependents, one other root and %d unknowns", len(candidates), hiddenUnknowns)
			}
			handler := NewServer(f.cfg, f.meta, f.blobs).PublicHandler()
			start := f.sql.queries.Load()
			out := assertReadStatus(t, handler, path, http.StatusOK)
			if work := f.sql.queries.Load() - start; work > 10 {
				t.Errorf("detail issued %d SQL statements, want at most 10", work)
			}
			want := []ResourceRelation{{Registry: "allies", Kind: "skill", Name: "parent"}}
			for i := 1; i <= 12; i++ {
				want = append(want, ResourceRelation{Registry: "fixture", Kind: "skill", Name: fmt.Sprintf("skill-%04d", i)})
			}
			revisionPath := path + "/revisions/" + string(f.digests[0])
			for _, response := range []*httptest.ResponseRecorder{out, assertReadStatus(t, handler, revisionPath, http.StatusOK)} {
				var detail struct {
					RequiredBy []ResourceRelation `json:"required_by"`
				}
				if err := json.Unmarshal(response.Body.Bytes(), &detail); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(detail.RequiredBy, want) {
					t.Fatalf("dependents = %v, want %v", detail.RequiredBy, want)
				}
			}
			later := f.seedResource(t, f.reg, f.commit, KindSkill, "unindexed-z", store.RevisionDigest(readDigest("unindexed-z")), "", true)
			f.corruptFindings(t, later.ContentDigest)
			assertReadStatus(t, handler, path, http.StatusInternalServerError)
			f.seedResource(t, f.reg, f.commit, KindSkill, "unindexed", store.RevisionDigest(readDigest("unindexed")), "", true)
			f.seedResource(t, f.reg, f.commit, KindSkill, "z-later", store.RevisionDigest(readDigest("z-later")), "{", true)
			out = assertReadStatus(t, handler, path, http.StatusOK)
			if strings.Contains(out.Body.String(), `"required_by"`) {
				t.Fatalf("visible unknown must suppress required_by: %s", out.Body)
			}
			exact := assertReadStatus(t, handler, revisionPath, http.StatusOK)
			if strings.Contains(exact.Body.String(), `"required_by"`) {
				t.Fatalf("visible unknown must also suppress revision required_by: %s", exact.Body)
			}
		})
	}
}

func TestRequiredByUnknownBeforeUnindexedTarget(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			f := openMarketplaceReads(t, backend, 1)
			seed := func(name, requires string) store.RevisionDigest {
				digest := store.RevisionDigest(readDigest(name))
				f.seedResource(t, f.reg, f.commit, KindSkill, name, digest, requires, true)
				return digest
			}
			target := seed("b-target", "")
			const match = `[{"kind":"skill","name":"b-target"}]`
			seed("c-match", match)
			f.corruptFindings(t, seed("d-corrupt", match))
			handler := NewServer(f.cfg, f.meta, f.blobs).PublicHandler()
			path := "/api/v1/resources/fixture/skill/b-target"
			assertReadStatus(t, handler, path, http.StatusInternalServerError)
			seed("a-unknown", "")
			checkUnknown := func(t *testing.T) {
				for _, url := range []string{path, path + "/revisions/" + string(target)} {
					out := readRequest(handler, url)
					if out.Code != http.StatusOK || strings.Contains(out.Body.String(), `"required_by"`) {
						t.Errorf("GET %s: want 200 without required_by, got %d: %s", url, out.Code, out.Body)
					}
				}
			}
			t.Run("corrupt-assessment", checkUnknown)
			seed("c-bad", "{")
			t.Run("malformed-requires", checkUnknown)
		})
	}
}

type fullSearchBackend interface {
	store.MetadataStore
	store.ManagedConfigurationStore
	store.PublicationStore
	store.ManagedRefreshAttemptStore
	store.BlobOwnerStore
	store.BlobOwnerMaintenanceStore
}

type fullSearchReads struct {
	fullSearchBackend
}

// spec: marketplace-catalog-performance/browse-projection-preserves-winners-and-validation
func TestMarketplaceReadBrowseProjection(t *testing.T) {
	compare := func(t *testing.T, sql *observedReadSQL, projected, full http.Handler, path string, wantHydrated int) *httptest.ResponseRecorder {
		t.Helper()
		old := assertReadStatus(t, full, path, http.StatusOK)
		var hydratedRequires int
		sql.fail = func(_ context.Context, query string, _ []any) error {
			if strings.Contains(query, "ORDER BY rr.registry_id, rr.kind, rr.name, rr.content_digest DESC") &&
				strings.Contains(query, "COALESCE(rr.requires") {
				hydratedRequires++
			}
			return nil
		}
		defer func() { sql.fail = nil }()
		new := assertReadStatus(t, projected, path, http.StatusOK)
		if !reflect.DeepEqual(old.Body.Bytes(), new.Body.Bytes()) {
			t.Fatalf("projected result for %s differs from full response: %s != %s", path, new.Body, old.Body)
		}
		if hydratedRequires != wantHydrated {
			t.Errorf("full-width search statements for %s = %d, want %d", path, hydratedRequires, wantHydrated)
		}
		return new
	}
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			f := openMarketplaceReads(t, backend, 50)
			winner := f.seedResource(t, f.reg, f.commit, KindSkill, "skill-0000", store.RevisionDigest("sha256:"+strings.Repeat("f", 64)), "[]", true)
			if _, err := f.db.ExecContext(context.Background(),
				"UPDATE resource_revisions SET description=$1 WHERE content_digest=$2", " \tFixture\u202e winner\n", winner.ContentDigest); err != nil {
				t.Fatal(err)
			}
			f.cfg.Revocations.Revisions = []string{"reads-fixture/fixture-reg/skill/skill-0001@" + string(f.digests[1])}
			projected := NewServer(f.cfg, f.meta, f.blobs).PublicHandler()
			full := NewServer(f.cfg, fullSearchReads{f.meta.(fullSearchBackend)}, f.blobs).PublicHandler()
			for _, tc := range []struct {
				path         string
				wantHydrated int
			}{
				{"/api/v1/search?limit=1", 0},
				{"/api/v1/search?limit=50&offset=1", 0},
				{"/api/v1/search?q=skill-000&limit=1", 1},
				{"/api/v1/search?kind=skill&limit=1", 1},
				{"/api/v1/search?registry=fixture&limit=1", 1},
				{"/api/v1/search?sort=installations&limit=1", 1},
			} {
				new := compare(t, f.sql, projected, full, tc.path, tc.wantHydrated)
				if tc.path == "/api/v1/search?limit=1" && (!strings.Contains(new.Body.String(), string(winner.ContentDigest)) ||
					!strings.Contains(new.Body.String(), `"total":49`) || !strings.Contains(new.Body.String(), `"description":"Fixture winner"`)) {
					t.Fatalf("incorrect winner or total: %s", new.Body)
				}
			}
			f.corruptFindings(t, f.digests[49])
			for _, handler := range []http.Handler{full, projected} {
				assertReadStatus(t, handler, "/api/v1/search?limit=1", http.StatusInternalServerError)
			}
			t.Run("database", func(t *testing.T) {
				f := openMarketplaceReads(t, backend, 1)
				f.cfg.Management.Mode = "database"
				f.cfg.Management.AllowedOrigins = []string{"https://example.com"}
				f.cfg.Policy = config.Policy{LicenseAllowlist: []string{"MIT"}, LicenseUndeclared: "reject"}
				f.cfg.Registries = []config.Registry{{
					ID: string(f.reg.ID), Slug: f.reg.Slug, Origin: f.reg.Origins[0], Ref: f.reg.Ref,
					Acquisition: string(f.reg.Acquisition), License: "MIT", Roots: []config.RegistryRoot{{Path: "team"}},
				}}
				adoptManagedConfiguration(t, f.meta, f.cfg)
				projected := NewServer(f.cfg, f.meta, f.blobs).PublicHandler()
				full := NewServer(f.cfg, fullSearchReads{f.meta.(fullSearchBackend)}, f.blobs).PublicHandler()
				out := compare(t, f.sql, projected, full, "/api/v1/search?limit=1", 1)
				if !strings.Contains(out.Body.String(), string(f.digests[0])) {
					t.Fatalf("database-mode browse omitted the seeded resource: %s", out.Body)
				}
			})
		})
	}
}

// spec: marketplace-catalog-performance/read-costs-are-measurable-without-identifiers
// spec: marketplace-catalog-performance/failure-causes-remain-distinct
func TestMarketplaceReadDiagnostics(t *testing.T) {
	f := openMarketplaceReads(t, "sqlite", 50)
	server := NewServer(f.cfg, f.meta, f.blobs)
	handler := server.PublicHandler()
	const search = "/api/v1/search?q=fixture-private-query"
	assertReadStatus(t, handler, "/api/v1/search?limit=1", http.StatusOK)
	assertReadStatus(t, handler, "/api/v1/manifests/"+f.payload, http.StatusOK)
	assertReadStatus(t, handler, "/api/v1/resources/fixture/skill/skill-0000", http.StatusOK)
	for _, fault := range []struct {
		marker string
		err    error
	}{
		{"ORDER BY rr.registry_id, rr.kind, rr.name, rr.content_digest DESC", context.Canceled},
		{"ORDER BY rr.registry_id, rr.kind, rr.name, rr.content_digest DESC", context.DeadlineExceeded},
		{"ORDER BY rr.registry_id, rr.kind, rr.name, rr.content_digest DESC", errors.New("fixture-private-error")},
		{"FROM registries", errors.New("fixture-private-registry-error")},
	} {
		f.sql.fail = func(_ context.Context, query string, _ []any) error {
			if strings.Contains(query, fault.marker) {
				return fmt.Errorf("fixture-private-wrapper: %w", fault.err)
			}
			return nil
		}
		assertReadStatus(t, handler, search, http.StatusInternalServerError)
	}
	f.sql.fail = nil
	if _, err := f.db.ExecContext(context.Background(),
		"UPDATE resource_assessments SET policy_digest=$1", readDigest("different-policy")); err != nil {
		t.Fatal(err)
	}
	assertReadStatus(t, handler, "/api/v1/search?limit=1", http.StatusInternalServerError)

	f.db.SetMaxOpenConns(1)
	conn, err := f.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, httptest.NewRequest(http.MethodGet, "/api/v1/search", nil).WithContext(ctx))
	cancel()
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if out.Code != http.StatusServiceUnavailable {
		t.Fatalf("contended authority status = %d, want 503", out.Code)
	}
	scrape := assertReadStatus(t, server.OpsHandler(), "/metrics", http.StatusOK)
	if strings.Contains(scrape.Body.String(), "fixture-private") || strings.Contains(scrape.Body.String(), f.payload) ||
		strings.Contains(scrape.Body.String(), "reads-fixture") {
		t.Fatal("diagnostics leaked a raw identifier, query, or error")
	}
	families := parseMetricFamilies(t, scrape.Body.Bytes())
	for _, cause := range []string{"cancelled", "deadline", "store", "registry", "invalid"} {
		family := requireMetricFamily(t, families, "agent_marketplace_search_failures_total")
		if got := requireMetric(t, family, map[string]string{"cause": cause}).GetCounter().GetValue(); got != 1 {
			t.Errorf("%s failures = %v, want 1", cause, got)
		}
	}
	requests := requireMetricFamily(t, families, "agent_marketplace_requests_total")
	if got := requireMetric(t, requests, map[string]string{"listener": "public", "method": "get", "route": "/api/v1/search", "code": "500"}).GetCounter().GetValue(); got != 5 {
		t.Errorf("existing HTTP 500 accounting = %v, want 5", got)
	}
	latency := requireMetricFamily(t, families, "agent_marketplace_metadata_read_duration_seconds")
	counts := requireMetricFamily(t, families, "agent_marketplace_metadata_reads_total")
	for _, expectation := range []struct {
		op, outcome string
		n           uint64
	}{{"authority", "ok", 8}, {"authority", "deadline", 1}, {"search", "ok", 3}, {"search", "cancelled", 1},
		{"search", "deadline", 1}, {"search", "error", 1}, {"registry_index", "error", 1}, {"manifest_owners", "ok", 1}, {"relation_candidates", "ok", 1}} {
		labels := map[string]string{"operation": expectation.op, "outcome": expectation.outcome}
		if got := requireMetric(t, latency, labels).GetHistogram().GetSampleCount(); got != expectation.n {
			t.Errorf("operation %v samples = %d, want %d", labels, got, expectation.n)
		}
		if got := requireMetric(t, counts, labels).GetCounter().GetValue(); got != float64(expectation.n) {
			t.Errorf("operation %v count = %v, want %d", labels, got, expectation.n)
		}
	}
	connections := requireMetricFamily(t, families, "agent_marketplace_metadata_pool_connections")
	for _, state := range []string{"open", "in_use", "idle"} {
		requireMetric(t, connections, map[string]string{"state": state})
	}
	for _, metric := range []string{"agent_marketplace_metadata_pool_waits_total", "agent_marketplace_metadata_pool_wait_seconds_total"} {
		if got := requireMetricFamily(t, families, metric).GetMetric()[0].GetCounter().GetValue(); got <= 0 {
			t.Errorf("%s = %v after actual pool contention", metric, got)
		}
	}
	for metric, size := range map[string]float64{
		"agent_marketplace_manifest_resources": 50, "agent_marketplace_relation_candidates": 12,
	} {
		if got := requireMetricFamily(t, families, metric).GetMetric()[0].GetHistogram(); got.GetSampleCount() != 1 || got.GetSampleSum() != size {
			t.Errorf("%s observed %d sizes summing to %v, want one of size %v", metric, got.GetSampleCount(), got.GetSampleSum(), size)
		}
	}
}
