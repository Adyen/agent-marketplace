package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/fsblob"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/postgres"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/sqlite"
	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type optInConditionalStore struct {
	store.MetadataStore
	inner       store.MetadataStore
	conditional atomic.Int64
	ordinary    atomic.Int64
}

func (s *optInConditionalStore) OwnsCatalogProjectionStore(meta store.MetadataStore) bool {
	return meta == s
}

func (s *optInConditionalStore) ReadCatalogProjectionPageConditional(ctx context.Context, req store.CatalogProjectionPageRequest, unchanged func(store.CatalogVersion) bool) (store.CatalogProjectionPage, bool, error) {
	s.conditional.Add(1)
	return s.inner.(store.ConditionalCatalogProjectionStore).ReadCatalogProjectionPageConditional(ctx, req, unchanged)
}

func (s *optInConditionalStore) ReadCatalogProjectionPage(ctx context.Context, req store.CatalogProjectionPageRequest) (store.CatalogProjectionPage, error) {
	s.ordinary.Add(1)
	return s.inner.ReadCatalogProjectionPage(ctx, req)
}

func (s *optInConditionalStore) CurrentManagedConfiguration(ctx context.Context, id store.MarketplaceID) (store.ManagedChange, error) {
	return s.inner.(store.ManagedConfigurationStore).CurrentManagedConfiguration(ctx, id)
}

type sqliteOverrideStore struct {
	*sqlite.Store
	ordinary atomic.Int64
}

func (s *sqliteOverrideStore) ReadCatalogProjectionPage(ctx context.Context, req store.CatalogProjectionPageRequest) (store.CatalogProjectionPage, error) {
	s.ordinary.Add(1)
	return s.Store.ReadCatalogProjectionPage(ctx, req)
}

type postgresOverrideStore struct {
	*postgres.Store
	ordinary atomic.Int64
}

func (s *postgresOverrideStore) ReadCatalogProjectionPage(ctx context.Context, req store.CatalogProjectionPageRequest) (store.CatalogProjectionPage, error) {
	s.ordinary.Add(1)
	return s.Store.ReadCatalogProjectionPage(ctx, req)
}

type conditionalBackend struct {
	name      string
	meta      store.MetadataStore
	exec      func(ctx context.Context, query string, args ...any) error
	queryInt  func(ctx context.Context, query string) (int64, error)
	queryRows func(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	table     func(name string) string
	ph        func(n int) string
	override  func(root store.MetadataStore) (store.MetadataStore, *atomic.Int64)
}

func openConditionalBackend(t *testing.T, name string) conditionalBackend {
	t.Helper()
	ctx := context.Background()

	if name == "postgres" {
		dsn := os.Getenv("POSTGRES_DSN")
		if dsn == "" {
			t.Skip("POSTGRES_DSN is required for the PostgreSQL backend")
		}
		schema := fmt.Sprintf("am_t_%d", time.Now().UnixNano())
		pg := postgres.NewWithSchema(dsn, schema)
		if err := pg.Open(ctx); err != nil {
			t.Fatalf("open postgres: %v", err)
		}
		pgDB, err := sql.Open("pgx", dsn)
		if err != nil {
			t.Fatalf("open raw postgres: %v", err)
		}
		quoted := pgx.Identifier{schema}.Sanitize()
		t.Cleanup(func() {
			_ = pg.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = pgDB.ExecContext(ctx, "DROP SCHEMA IF EXISTS "+quoted+" CASCADE")
			_ = pgDB.Close()
		})
		return conditionalBackend{
			name: "postgres",
			meta: pg,
			exec: func(ctx context.Context, query string, args ...any) error {
				_, err := pgDB.ExecContext(ctx, query, args...)
				return err
			},
			queryInt: func(ctx context.Context, query string) (int64, error) {
				var value int64
				err := pgDB.QueryRowContext(ctx, query).Scan(&value)
				return value, err
			},
			queryRows: pgDB.QueryContext,
			table:     func(name string) string { return quoted + "." + name },
			ph:        func(n int) string { return fmt.Sprintf("$%d", n) },
			override: func(root store.MetadataStore) (store.MetadataStore, *atomic.Int64) {
				w := &postgresOverrideStore{Store: root.(*postgres.Store)}
				return w, &w.ordinary
			},
		}
	}

	path := filepath.Join(t.TempDir(), "metadata.db")
	lite := sqlite.New(path)
	if err := lite.Open(ctx); err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	liteDB, err := sql.Open("sqlite", "file:"+url.PathEscape(path)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	t.Cleanup(func() { _ = lite.Close(); _ = liteDB.Close() })
	return conditionalBackend{
		name: "sqlite",
		meta: lite,
		exec: func(ctx context.Context, query string, args ...any) error {
			_, err := liteDB.ExecContext(ctx, query, args...)
			return err
		},
		queryInt: func(ctx context.Context, query string) (int64, error) {
			var value int64
			err := liteDB.QueryRowContext(ctx, query).Scan(&value)
			return value, err
		},
		queryRows: liteDB.QueryContext,
		table:     func(name string) string { return name },
		ph:        func(int) string { return "?" },
		override: func(root store.MetadataStore) (store.MetadataStore, *atomic.Int64) {
			w := &sqliteOverrideStore{Store: root.(*sqlite.Store)}
			return w, &w.ordinary
		},
	}
}

func (b conditionalBackend) tableRows(t *testing.T, ctx context.Context, name string) []string {
	t.Helper()
	rows, err := b.queryRows(ctx, "SELECT * FROM "+b.table(name))
	if err != nil {
		t.Fatalf("dump %s: %v", name, err)
	}
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatalf("columns %s: %v", name, err)
	}
	var out []string
	for rows.Next() {
		values := make([]any, len(columns))
		dest := make([]any, len(columns))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			t.Fatalf("scan %s: %v", name, err)
		}
		data, err := json.Marshal(values)
		if err != nil {
			t.Fatalf("marshal %s row: %v", name, err)
		}
		out = append(out, string(data))
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows %s: %v", name, err)
	}
	sort.Strings(out)
	return out
}

func catalogTestConfig() config.Config {
	return config.Config{
		Instance:          config.Instance{ID: "mp"},
		CatalogProjection: config.CatalogProjection{Enabled: true},
	}
}

func catalogGet(t *testing.T, handler http.Handler, path, etag string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	return response
}

// spec: marketplace-catalog-performance/supported-catalog-page-sizes-and-conditional-responses
// spec: marketplace-catalog-performance/validators-preserve-matching-and-rejection-behavior
func TestCatalogConditionalSkipsDecoratedRead(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"sqlite", "postgres"} {
		t.Run(name+"/opt-in", func(t *testing.T) {
			backend := openConditionalBackend(t, name)
			seedCatalog(t, ctx, backend.meta, []string{KindCollection, KindCommand, KindHook, KindMcpServer, KindSkill, KindSubagent})
			wrapped := &optInConditionalStore{MetadataStore: backend.meta, inner: backend.meta}
			handler := NewServer(catalogTestConfig(), wrapped, fsblob.New(t.TempDir())).PublicHandler()

			for _, limit := range []int{1, 100, 500} {
				response := catalogGet(t, handler, fmt.Sprintf("/api/v1/catalog?limit=%d", limit), "")
				if response.Code != http.StatusOK {
					t.Fatalf("limit %d = %d: %s", limit, response.Code, response.Body.String())
				}
				var page CatalogPage
				if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
					t.Fatalf("limit %d body: %v", limit, err)
				}
				wantRows, wantComplete := 6, true
				if limit == 1 {
					wantRows, wantComplete = 1, false
				}
				if len(page.Resources) != wantRows || page.Complete != wantComplete {
					t.Fatalf("limit %d = %d resources complete=%v, want %d/%v", limit, len(page.Resources), page.Complete, wantRows, wantComplete)
				}
				if page.NextCursor == "" != wantComplete {
					t.Fatalf("limit %d cursor presence does not match complete=%v", limit, wantComplete)
				}
			}

			first := catalogGet(t, handler, "/api/v1/catalog?limit=1", "")
			var firstPage CatalogPage
			if first.Code != http.StatusOK || json.Unmarshal(first.Body.Bytes(), &firstPage) != nil || firstPage.NextCursor == "" {
				t.Fatalf("limit-1 page = %d: %s", first.Code, first.Body.String())
			}
			etag := first.Header().Get("ETag")
			if etag == "" {
				t.Fatal("initial page has no ETag")
			}
			continued := catalogGet(t, handler, "/api/v1/catalog?limit=5&after="+url.QueryEscape(string(firstPage.NextCursor)), "")
			if continued.Code != http.StatusOK {
				t.Fatalf("continuation = %d: %s", continued.Code, continued.Body.String())
			}
			var rest CatalogPage
			if err := json.Unmarshal(continued.Body.Bytes(), &rest); err != nil || len(rest.Resources) != 5 || !rest.Complete {
				t.Fatalf("continuation body = %d resources complete=%v, err %v", len(rest.Resources), rest.Complete, err)
			}
			if got := catalogGet(t, handler, "/api/v1/catalog?after="+url.QueryEscape(string(firstPage.NextCursor)), etag).Code; got != http.StatusBadRequest {
				t.Fatalf("continuation validator = %d, want 400", got)
			}

			wrapped.ordinary.Store(0)
			wrapped.conditional.Store(0)
			for name, validator := range map[string]string{
				"strong":   etag,
				"weak":     "W/" + etag,
				"list":     `"other", ` + etag,
				"wildcard": "*",
			} {
				response := catalogGet(t, handler, "/api/v1/catalog", validator)
				if response.Code != http.StatusNotModified || response.Body.Len() != 0 {
					t.Fatalf("%s validator = %d/%q, want bodyless 304", name, response.Code, response.Body.String())
				}
				assertCatalogHeaders(t, response)
			}
			head := httptest.NewRecorder()
			headReq := httptest.NewRequest(http.MethodHead, "/api/v1/catalog", nil)
			headReq.Header.Set("If-None-Match", etag)
			handler.ServeHTTP(head, headReq)
			if head.Code != http.StatusNotModified || head.Body.Len() != 0 {
				t.Fatalf("HEAD conditional = %d/%q, want bodyless 304", head.Code, head.Body.String())
			}
			assertCatalogHeaders(t, head)
			if wrapped.conditional.Load() != 5 {
				t.Fatalf("conditional store method ran %d times, want 5", wrapped.conditional.Load())
			}
			if wrapped.ordinary.Load() != 0 {
				t.Fatalf("ordinary decorated read ran %d times under matching validators", wrapped.ordinary.Load())
			}

			stale := catalogGet(t, handler, "/api/v1/catalog", `"stale-validator"`)
			if stale.Code != http.StatusOK {
				t.Fatalf("non-matching validator = %d, want full 200", stale.Code)
			}
			var page CatalogPage
			if err := json.Unmarshal(stale.Body.Bytes(), &page); err != nil || len(page.Resources) != 6 {
				t.Fatalf("non-matching body = %d resources, err %v", len(page.Resources), err)
			}
			if got := catalogGet(t, handler, "/api/v1/catalog", `"unclosed`).Code; got != http.StatusBadRequest {
				t.Fatalf("malformed validator = %d, want 400", got)
			}
		})

		t.Run(name+"/wrapper-without-opt-in", func(t *testing.T) {
			backend := openConditionalBackend(t, name)
			seedCatalog(t, ctx, backend.meta, []string{KindSkill})
			wrapped, ordinary := backend.override(backend.meta)
			handler := NewServer(catalogTestConfig(), wrapped, fsblob.New(t.TempDir())).PublicHandler()
			first := catalogGet(t, handler, "/api/v1/catalog", "")
			if first.Code != http.StatusOK {
				t.Fatalf("initial = %d", first.Code)
			}
			ordinary.Store(0)
			matching := catalogGet(t, handler, "/api/v1/catalog", first.Header().Get("ETag"))
			if matching.Code != http.StatusNotModified || matching.Body.Len() != 0 {
				t.Fatalf("wrapper matching validator = %d, want 304", matching.Code)
			}
			if ordinary.Load() == 0 {
				t.Fatal("wrapper ordinary override was bypassed by a promoted conditional method")
			}
			fresh := catalogGet(t, handler, "/api/v1/catalog", `"stale"`)
			if fresh.Code != http.StatusOK || ordinary.Load() != 2 {
				t.Fatalf("wrapper non-matching = %d with %d ordinary reads, want 200 and 2", fresh.Code, ordinary.Load())
			}
		})

		t.Run(name+"/empty", func(t *testing.T) {
			backend := openConditionalBackend(t, name)
			if err := backend.meta.PutMarketplace(ctx, store.Marketplace{ID: "mp", Name: "Empty", CanonicalURL: "https://marketplace.test"}); err != nil {
				t.Fatal(err)
			}
			if err := backend.meta.PutRegistry(ctx, store.Registry{ID: "src", Slug: "source", Ref: "main", Listed: true, Acquisition: store.AcquisitionMirror}); err != nil {
				t.Fatal(err)
			}
			handler := NewServer(catalogTestConfig(), backend.meta, fsblob.New(t.TempDir())).PublicHandler()
			response := catalogGet(t, handler, "/api/v1/catalog", "")
			if response.Code != http.StatusOK {
				t.Fatalf("empty catalog = %d: %s", response.Code, response.Body.String())
			}
			var page CatalogPage
			if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			if len(page.Resources) != 0 || !page.Complete || page.NextCursor != "" {
				t.Fatalf("empty catalog page = %+v", page)
			}
		})
	}
}

// spec: marketplace-catalog-performance/mutation-and-unchanged-version-corruption-cannot-produce-stale-304
// spec: marketplace-catalog-performance/invalid-data-is-rejected-and-valid-sources-remain-sanitized
func TestCatalogConditionalDeferredDigestMismatch(t *testing.T) {
	ctx := context.Background()
	skillCoordinate := store.ResourceCoordinate{Marketplace: "mp", Registry: "src", Kind: KindSkill, Name: KindSkill}
	skillDigest := store.RevisionDigest("sha256:" + strings.Repeat("a", 64))
	for _, name := range []string{"sqlite", "postgres"} {
		t.Run(name, func(t *testing.T) {
			backend := openConditionalBackend(t, name)
			seedCatalog(t, ctx, backend.meta, []string{KindSkill, KindCollection})
			handler := NewServer(catalogTestConfig(), backend.meta, fsblob.New(t.TempDir())).PublicHandler()
			valid := catalogGet(t, handler, "/api/v1/catalog", "")
			if valid.Code != http.StatusOK {
				t.Fatalf("valid control = %d: %s", valid.Code, valid.Body.String())
			}
			etag := valid.Header().Get("ETag")
			assessed, err := backend.meta.GetResourceRevision(ctx, skillCoordinate, skillDigest)
			if err != nil {
				t.Fatal(err)
			}
			if err := backend.exec(ctx, fmt.Sprintf("UPDATE %s SET analyzer_version=%s WHERE assessment_digest=%s", backend.table("resource_assessments"), backend.ph(1), backend.ph(2)), "tampered/v2", string(assessed.Assessment.AssessmentDigest)); err != nil {
				t.Fatal(err)
			}
			if got := catalogGet(t, handler, "/api/v1/catalog", "").Code; got != http.StatusInternalServerError {
				t.Fatalf("ordinary read with tampered analyzer_version = %d, want 500", got)
			}
			if got := catalogGet(t, handler, "/api/v1/catalog", etag).Code; got != http.StatusNotModified {
				t.Fatalf("matching validator with deferred digest mismatch = %d, want 304", got)
			}
		})
	}
}

// spec: marketplace-catalog-performance/reads-do-not-mutate-authoritative-state-or-escape-the-marketplace
func TestCatalogReadOnlyScope(t *testing.T) {
	ctx := context.Background()
	tables := []string{"marketplaces", "registries", "registry_occurrences", "registry_heads", "resource_revisions", "resource_occurrences", "resource_assessments", "current_resource_occurrences", "current_resource_assessments", "collection_revisions", "revocations", "catalog_versions"}
	for _, name := range []string{"sqlite", "postgres"} {
		t.Run(name, func(t *testing.T) {
			backend := openConditionalBackend(t, name)
			seedCatalog(t, ctx, backend.meta, []string{KindSkill})
			if got, err := backend.queryInt(ctx, "SELECT 7"); err != nil || got != 7 {
				t.Fatalf("queryInt self-check = %d, %v, want 7", got, err)
			}
			other := store.ResourceCoordinate{Marketplace: "other-mp", Registry: "other-src", Kind: KindSkill, Name: "foreign"}
			mustDo := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			mustDo(backend.meta.PutMarketplace(ctx, store.Marketplace{ID: "other-mp", Name: "Other", CanonicalURL: "https://other.test"}))
			mustDo(backend.meta.PutRegistry(ctx, store.Registry{ID: "other-src", Slug: "other", Ref: "main", Acquisition: store.AcquisitionMirror, Listed: true}))
			mustDo(backend.meta.PutRegistryOccurrence(ctx, store.RegistryOccurrence{RegistryID: "other-src", Ref: "main", Commit: "cccccccccccccccccccccccccccccccccccccccc", RegistryRevisionManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("f", 64)), Acquisition: store.AcquisitionMirror}))
			mustDo(backend.meta.PutResourceRevision(ctx, store.ResourceRevision{Coordinate: other, ContentDigest: store.RevisionDigest("sha256:" + strings.Repeat("7", 64))}))
			mustDo(backend.meta.PutResourceOccurrence(ctx, store.ResourceOccurrence{Coordinate: other, ContentDigest: store.RevisionDigest("sha256:" + strings.Repeat("7", 64)), Commit: "cccccccccccccccccccccccccccccccccccccccc"}))
			otherRevision := store.ResourceRevision{Coordinate: other, ContentDigest: store.RevisionDigest("sha256:" + strings.Repeat("7", 64))}
			assessment := testRevisionAssessment(t, otherRevision, store.AssessmentDecisionAllow)
			mustDo(backend.meta.PutResourceAssessment(ctx, assessment))
			mustDo(backend.meta.SetCurrentResourceAssessment(ctx, assessment))
			mustDo(backend.meta.SetRegistryHead(ctx, "other-src", "cccccccccccccccccccccccccccccccccccccccc", ""))

			snapshot := func() map[string][]string {
				out := map[string][]string{}
				for _, name := range tables {
					out[name] = backend.tableRows(t, ctx, name)
				}
				version, err := backend.queryInt(ctx, fmt.Sprintf("SELECT version FROM %s WHERE singleton=1", backend.table("catalog_versions")))
				if err != nil {
					t.Fatal(err)
				}
				out["catalog_version"] = []string{fmt.Sprint(version)}
				return out
			}
			before := snapshot()
			if len(before["resource_revisions"]) != 2 {
				t.Fatalf("before resource_revisions = %d rows, want 2 known resources", len(before["resource_revisions"]))
			}
			if v, _ := strconv.Atoi(before["catalog_version"][0]); v <= 0 {
				t.Fatalf("before catalog version = %q", before["catalog_version"][0])
			}

			blobs := &countingBlobStore{BlobStore: fsblob.New(t.TempDir())}
			handler := NewServer(catalogTestConfig(), backend.meta, blobs).PublicHandler()
			ok := catalogGet(t, handler, "/api/v1/catalog", "")
			if ok.Code != http.StatusOK {
				t.Fatalf("success = %d", ok.Code)
			}
			var page CatalogPage
			if err := json.Unmarshal(ok.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			if len(page.Resources) == 0 {
				t.Fatal("own marketplace page is empty")
			}
			for _, resource := range page.Resources {
				if resource.Name == "foreign" {
					t.Fatal("catalog leaked the other Marketplace's resource")
				}
			}
			if got := catalogGet(t, handler, "/api/v1/catalog", ok.Header().Get("ETag")).Code; got != http.StatusNotModified {
				t.Fatalf("conditional = %d", got)
			}
			if got := catalogGet(t, handler, "/api/v1/catalog?limit=nope", "").Code; got != http.StatusBadRequest {
				t.Fatalf("rejected = %d", got)
			}
			cancelled, cancel := context.WithCancel(context.Background())
			cancel()
			failReq := httptest.NewRequest(http.MethodGet, "/api/v1/catalog", nil).WithContext(cancelled)
			failResponse := httptest.NewRecorder()
			handler.ServeHTTP(failResponse, failReq)
			if failResponse.Code != http.StatusServiceUnavailable {
				t.Fatalf("failed request = %d, want 503", failResponse.Code)
			}
			if blobs.gets != 0 {
				t.Fatalf("catalog requests read %d blobs", blobs.gets)
			}
			if blobs.puts != 0 || blobs.deletes != 0 {
				t.Fatalf("catalog requests wrote blobs: puts=%d deletes=%d", blobs.puts, blobs.deletes)
			}
			if after := snapshot(); !reflect.DeepEqual(after, before) {
				t.Fatalf("declared tables changed: before=%v after=%v", before, after)
			}
			foreign, err := backend.meta.ReadCatalogProjectionPage(ctx, store.CatalogProjectionPageRequest{Marketplace: "other-mp", Limit: 10})
			if err != nil || len(foreign.Resources) != 1 || foreign.Resources[0].Coordinate.Name != "foreign" {
				t.Fatalf("other marketplace page = %+v, %v", foreign, err)
			}
		})
	}
}
