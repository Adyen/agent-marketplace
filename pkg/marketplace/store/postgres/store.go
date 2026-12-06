package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/internal/sqlstore"
	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
)

var _ store.MetadataStore = (*Store)(nil)

// Store is a PostgreSQL-backed [store.MetadataStore].
type Store struct {
	*sqlstore.Base
	dsn    string
	schema string
}

// New returns a PostgreSQL metadata store for the given DSN.
func New(dsn string) *Store {
	s := &Store{dsn: dsn}
	s.Base = &sqlstore.Base{Self: s}
	return s
}

// NewWithSchema returns a PostgreSQL metadata store that creates and uses the
// named schema. This is useful for isolating concurrent test runs against a
// shared database.
func NewWithSchema(dsn, schema string) *Store {
	s := &Store{dsn: withSearchPath(dsn, schema), schema: schema}
	s.Base = &sqlstore.Base{Self: s}
	return s
}

func withSearchPath(dsn, schema string) string {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err == nil {
			q := u.Query()
			q.Set("search_path", schema)
			u.RawQuery = q.Encode()
			return u.String()
		}
	}
	re := regexp.MustCompile(`\bsearch_path=[^ ]*`)
	if re.MatchString(dsn) {
		return re.ReplaceAllString(dsn, "search_path="+schema)
	}
	return dsn + " search_path=" + schema
}

// Open opens the database, creates the configured schema if necessary, and
// applies any pending migrations.
func (s *Store) Open(ctx context.Context) error {
	if s.dsn == "" {
		return fmt.Errorf("%w: missing database DSN", store.ErrTopology)
	}

	db, err := sql.Open("pgx", s.dsn)
	if err != nil {
		return store.SanitizeDSNError(fmt.Errorf("open postgres: %w", err), s.dsn)
	}
	s.Base = &sqlstore.Base{
		DB:   db,
		Q:    db,
		Self: s,
		Dialect: sqlstore.Dialect{
			Postgres:         true,
			CatalogBatchSize: 500,
			WrapStore: func(b *sqlstore.Base) store.MetadataStore {
				return &Store{Base: b, dsn: s.dsn, schema: s.schema}
			},
		},
	}

	if s.schema != "" {
		if err = ensureSchema(ctx, db, s.schema); err != nil {
			_ = db.Close()
			return store.SanitizeDSNError(fmt.Errorf("create schema: %w", err), s.dsn)
		}
	}
	if err := sqlstore.RunMigrations(ctx, db, true, nil); err != nil {
		_ = db.Close()
		return store.SanitizeDSNError(fmt.Errorf("run migrations: %w", err), s.dsn)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return store.SanitizeDSNError(fmt.Errorf("ping postgres: %w", err), s.dsn)
	}
	return nil
}

func ensureSchema(ctx context.Context, db *sql.DB, schema string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	rollback := func(err error) error {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.ExecContext(ctx,
		"SELECT pg_advisory_xact_lock(hashtext($1)::bigint)",
		"agent-marketplace:metadata-schema:"+schema,
	); err != nil {
		return rollback(err)
	}
	if _, err := tx.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+pgx.Identifier{schema}.Sanitize()); err != nil {
		return rollback(err)
	}
	return tx.Commit()
}
