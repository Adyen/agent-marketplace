package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	marketplaceartifact "github.com/Adyen/agent-marketplace/pkg/marketplace/artifact"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/fsblob"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/postgres"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/sqlite"
)

type readSQL interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type observedReadSQL struct {
	readSQL
	queries atomic.Int64
	owners  atomic.Int64
	fail    func(context.Context, string, []any) error
}

func (q *observedReadSQL) QueryContext(ctx context.Context, text string, args ...any) (*sql.Rows, error) {
	q.queries.Add(1)
	if strings.Contains(text, "ORDER BY rr.registry_id, rr.kind, rr.name") && strings.Contains(text, "WHERE rr.marketplace_id=$1 AND rr.content_digest") {
		q.owners.Add(1)
	}
	if q.fail != nil {
		if err := q.fail(ctx, text, args); err != nil {
			return nil, err
		}
	}
	return q.readSQL.QueryContext(ctx, text, args...)
}

func (q *observedReadSQL) QueryRowContext(ctx context.Context, text string, args ...any) *sql.Row {
	q.queries.Add(1)
	return q.readSQL.QueryRowContext(ctx, text, args...)
}

func (q *observedReadSQL) ExecContext(ctx context.Context, text string, args ...any) (sql.Result, error) {
	q.queries.Add(1)
	return q.readSQL.ExecContext(ctx, text, args...)
}

type marketplaceReadsFixture struct {
	meta    store.MetadataStore
	sql     *observedReadSQL
	db      *sql.DB
	cfg     config.Config
	blobs   store.BlobStore
	reg     store.Registry
	commit  string
	payload string
	digests []store.RevisionDigest
}

func readDigest(value string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(value)))
}

func openMarketplaceReads(t testing.TB, backend string, size int) marketplaceReadsFixture {
	t.Helper()
	ctx := context.Background()
	f := marketplaceReadsFixture{
		cfg: config.Config{Instance: config.Instance{ID: "reads-fixture", Name: "Reads", CanonicalURL: "https://example.com"}},
		reg: store.Registry{ID: "fixture-reg", Slug: "fixture", Ref: "main", Listed: true, Acquisition: store.AcquisitionMirror,
			Origins: []string{"https://example.com/fixture.git"}, Roots: []store.RegistryRoot{{Path: "team"}}},
		commit: strings.Repeat("a", 40),
		blobs:  fsblob.New(t.TempDir()),
	}
	if backend == "postgres" {
		dsn := os.Getenv("POSTGRES_DSN")
		if dsn == "" {
			t.Skip("POSTGRES_DSN is required for the PostgreSQL backend")
		}
		schema := fmt.Sprintf("reads_%d", time.Now().UnixNano())
		meta := postgres.NewWithSchema(dsn, schema)
		if err := meta.Open(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := meta.DB.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
				t.Error(err)
			}
			_ = meta.Close()
		})
		f.meta, f.db = meta, meta.DB
		f.sql = &observedReadSQL{readSQL: meta.Q}
		meta.Q = f.sql
	} else {
		meta := sqlite.New(t.TempDir() + "/reads.db")
		if err := meta.Open(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = meta.Close() })
		f.meta, f.db = meta, meta.DB
		f.sql = &observedReadSQL{readSQL: meta.Q}
		meta.Q = f.sql
	}
	if err := f.meta.PutMarketplace(ctx, store.Marketplace{ID: store.MarketplaceID(f.cfg.Instance.ID), Name: "Reads"}); err != nil {
		t.Fatal(err)
	}
	f.seedRegistry(t, f.reg, f.commit)
	resources := make([]marketplaceartifact.RevisionResource, 0, size+1)
	for i := range size {
		name := fmt.Sprintf("skill-%04d", i)
		digest := store.RevisionDigest(readDigest(name))
		f.digests = append(f.digests, digest)
		requires := "[]"
		if i > 0 && i <= 12 {
			requires = `[{"kind":"skill","name":"skill-0000","registry":"fixture","path":"team"}]`
		}
		rev := f.seedResource(t, f.reg, f.commit, KindSkill, name, digest, requires, true)
		resources = append(resources, marketplaceartifact.RevisionResource{
			Kind: KindSkill, Name: name, ContentDigest: string(digest), ArchiveDigest: string(rev.ArchiveDigest),
		})
	}
	if size == 520 {
		rev := f.seedResource(t, f.reg, f.commit, KindSkill, "z-shared-owner", f.digests[size-1], "[]", true)
		resources = append(resources, marketplaceartifact.RevisionResource{
			Kind: KindSkill, Name: rev.Coordinate.Name, ContentDigest: string(rev.ContentDigest), ArchiveDigest: string(rev.ArchiveDigest),
		})
	}
	data, digest, err := marketplaceartifact.CanonicalRegistryRevisionPayload(marketplaceartifact.RegistryRevisionManifest{
		SchemaVersion: marketplaceartifact.RegistryRevisionSchemaV1, Generator: "reads-fixture", Resources: resources,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.blobs.Put(ctx, store.ArchiveDigest(digest), data); err != nil {
		t.Fatal(err)
	}
	f.payload = digest
	return f
}

func (f marketplaceReadsFixture) seedRegistry(t testing.TB, reg store.Registry, commit string) {
	t.Helper()
	ctx := context.Background()
	if err := f.meta.PutRegistry(ctx, reg); err != nil {
		t.Fatal(err)
	}
	if err := f.meta.PutRegistryOccurrence(ctx, store.RegistryOccurrence{
		RegistryID: reg.ID, Ref: reg.Ref, Commit: commit, Roots: reg.Roots,
		RegistryRevisionManifestDigest: store.RevisionDigest(readDigest(commit)), Acquisition: reg.Acquisition,
	}); err != nil {
		t.Fatal(err)
	}
}

func (f marketplaceReadsFixture) seedResource(t testing.TB, reg store.Registry, commit, kind, name string, digest store.RevisionDigest, requires string, assessed bool) store.ResourceRevision {
	t.Helper()
	ctx := context.Background()
	rev := store.ResourceRevision{
		Coordinate:    store.ResourceCoordinate{Marketplace: store.MarketplaceID(f.cfg.Instance.ID), Registry: reg.ID, Kind: kind, Name: name},
		ContentDigest: digest, License: "MIT", Description: "Fixture skill",
		Requires: requires, ArchiveDigest: store.ArchiveDigest(readDigest("archive" + string(digest))),
	}
	if kind == KindCollection {
		rev.ArchiveDigest = ""
	}
	for _, err := range []error{
		f.meta.PutResourceRevision(ctx, rev),
		f.meta.PutResourceOccurrence(ctx, store.ResourceOccurrence{Coordinate: rev.Coordinate, ContentDigest: digest, Commit: commit,
			ManifestDigest: store.RevisionDigest(readDigest(commit)), SourcePath: "team/skills/" + name + "/SKILL.md"}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if assessed {
		f.assess(t, rev, store.AssessmentDecisionAllow)
	}
	return rev
}

func (f marketplaceReadsFixture) assess(t testing.TB, rev store.ResourceRevision, decision store.AssessmentDecision) {
	t.Helper()
	ctx := context.Background()
	assessment, err := store.FinalizeResourceAssessment(store.ResourceAssessment{
		Coordinate: rev.Coordinate, ContentDigest: rev.ContentDigest, AnalyzerVersion: "fixture",
		Decision: decision, PolicyDigest: store.PolicyDigest(readDigest("policy")),
		InspectionManifestDigest: store.RevisionDigest(readDigest("inspection")), AssessedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.meta.PutResourceAssessment(ctx, assessment); err != nil {
		t.Fatal(err)
	}
	if err := f.meta.SetCurrentResourceAssessment(ctx, assessment); err != nil {
		t.Fatal(err)
	}
}

func readRequest(handler http.Handler, path string) *httptest.ResponseRecorder {
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, httptest.NewRequest(http.MethodGet, path, nil))
	return out
}

func BenchmarkMarketplaceReads(b *testing.B) {
	for _, backend := range []string{"sqlite", "postgres"} {
		for _, size := range []int{50, 500, 2000} {
			b.Run(fmt.Sprintf("%s/%d", backend, size), func(b *testing.B) {
				f := openMarketplaceReads(b, backend, size)
				handler := NewServer(f.cfg, f.meta, f.blobs).PublicHandler()
				for _, route := range []struct{ name, path string }{
					{"browse", "/api/v1/search?limit=50"},
					{"manifest", "/api/v1/manifests/" + f.payload},
					{"relations", "/api/v1/resources/fixture/skill/skill-0000"},
				} {
					b.Run(route.name, func(b *testing.B) {
						b.ReportAllocs()
						const concurrency = 4
						if out := readRequest(handler, route.path); out.Code != http.StatusOK {
							b.Fatalf("status %d: %s", out.Code, out.Body.String())
						}
						ctx := context.Background()
						coord := store.ResourceCoordinate{Marketplace: store.MarketplaceID(f.cfg.Instance.ID), Registry: f.reg.ID, Kind: KindSkill, Name: "skill-0000"}
						candidates, err := f.meta.ListCurrentRequirementCandidates(ctx, coord.Marketplace, coord.Registry)
						if err != nil {
							b.Fatal(err)
						}
						before := f.db.Stats()
						start := f.sql.queries.Load()
						var failures atomic.Int64
						var peak atomic.Int64
						b.ResetTimer()
						var wg sync.WaitGroup
						for i := range concurrency {
							wg.Go(func() {
								for n := i; n < b.N; n += concurrency {
									if out := readRequest(handler, route.path); out.Code != http.StatusOK {
										failures.Add(1)
									}
									inUse := int64(f.db.Stats().InUse)
									for old := peak.Load(); inUse > old && !peak.CompareAndSwap(old, inUse); old = peak.Load() {
									}
								}
							})
						}
						wg.Wait()
						b.StopTimer()
						if count := failures.Load(); count != 0 {
							b.Fatalf("%d requests failed", count)
						}
						after := f.db.Stats()
						b.ReportMetric(float64(f.sql.queries.Load()-start)/float64(b.N), "sql/op")
						b.ReportMetric(float64(after.WaitCount-before.WaitCount)/float64(b.N), "waits/op")
						b.ReportMetric(float64(after.WaitDuration-before.WaitDuration)/float64(b.N), "pool-wait-ns/op")
						b.ReportMetric(float64(peak.Load()), "in-use-sampled")
						if route.name == "relations" {
							b.ReportMetric(float64(len(candidates)), "candidates/op")
						}
					})
				}
			})
		}
	}
}
