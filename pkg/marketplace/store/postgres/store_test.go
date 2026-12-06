package postgres_test

import (
	"context"
	"database/sql"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/postgres"
	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

func testDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("POSTGRES_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_DSN not set; skipping PostgreSQL tests")
	}
	return dsn
}

func testSchema(t *testing.T) string {
	s := strings.ToLower(t.Name())
	return regexp.MustCompile(`[^a-z0-9_]`).ReplaceAllString(s, "_")
}

func dropSchema(t *testing.T, dsn, schema string) {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("dropSchema open: %v", err)
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err = db.ExecContext(ctx, "DROP SCHEMA IF EXISTS "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
	if err != nil {
		t.Fatalf("dropSchema: %v", err)
	}
}

func newTestStore(t *testing.T) (*postgres.Store, string) {
	t.Helper()
	dsn := testDSN(t)
	schema := testSchema(t)
	s := postgres.NewWithSchema(dsn, schema)
	if err := s.Open(context.Background()); err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { dropSchema(t, dsn, schema) })
	t.Cleanup(func() { _ = s.Close() })
	return s, schema
}

func TestMigrationsAreRerunnable(t *testing.T) {
	dsn := testDSN(t)
	schema := testSchema(t)
	for i := 0; i < 2; i++ {
		s := postgres.NewWithSchema(dsn, schema)
		if err := s.Open(context.Background()); err != nil {
			t.Fatalf("Open %d: %v", i, err)
		}
		if err := s.Close(); err != nil {
			t.Fatalf("Close %d: %v", i, err)
		}
		db, err := sql.Open("pgx", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		// spec: digest-owner-lookup/postgresql-store-keeps-digest-owner-indexes
		for name, table := range map[string]string{
			"idx_resource_revisions_content":  "resource_revisions",
			"idx_current_assessments_content": "current_resource_assessments",
		} {
			var def string
			err := db.QueryRow("SELECT indexdef FROM pg_indexes WHERE schemaname=$1 AND indexname=$2 AND tablename=$3", schema, name, table).Scan(&def)
			if err != nil || strings.Contains(def, "UNIQUE") || !strings.Contains(def, "(marketplace_id, content_digest)") {
				t.Fatalf("index %s on %s: def=%q err=%v, want non-unique (marketplace_id, content_digest)", name, table, def, err)
			}
		}
	}
	dropSchema(t, dsn, schema)
}
