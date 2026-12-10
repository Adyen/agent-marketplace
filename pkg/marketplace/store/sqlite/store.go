package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/internal/sqlstore"

	_ "modernc.org/sqlite"
)

var _ store.MetadataStore = (*Store)(nil)

// Store is a SQLite-backed [store.MetadataStore].
type Store struct {
	*sqlstore.Base
	path  string
	stmts *stmtCache
}

// New returns a SQLite metadata store for the given file path. The file and
// parent directories are created on [Store.Open]. A path of ":memory:" is
// supported for testing.
func New(path string) *Store {
	s := &Store{path: path}
	s.Base = &sqlstore.Base{Self: s}
	return s
}

// Open opens the database, enables WAL, foreign keys, and a bounded busy
// timeout through modernc.org/sqlite's supported _pragma DSN options, and
// applies any pending migrations. SQLite is deliberately kept to one pooled
// connection: this serializes writes and prevents each connection from seeing
// a separate :memory: database.
func (s *Store) Open(ctx context.Context) error {
	if strings.TrimSpace(s.path) == "" {
		return fmt.Errorf("%w: missing database path", store.ErrTopology)
	}

	dsn, err := buildDSN(s.path)
	if err != nil {
		return store.SanitizeDSNError(fmt.Errorf("build sqlite DSN: %w", err), s.path)
	}
	if path := sqliteFilePath(s.path); path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return store.SanitizeDSNError(fmt.Errorf("create database directory: %w", err), s.path)
		}
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return store.SanitizeDSNError(fmt.Errorf("open sqlite: %w", err), s.path)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s.stmts = newStmtCache(db)
	s.Base = &sqlstore.Base{
		DB:   db,
		Q:    cachedDB{DB: db, cache: s.stmts},
		Self: s,
		Dialect: sqlstore.Dialect{
			CatalogBatchSize: 200,
			WrapTxQueryer:    func(tx *sql.Tx) sqlstore.Queryer { return newCachedTx(tx, s.stmts) },
			UncachedQueryer: func(b *sqlstore.Base) sqlstore.Queryer {
				if b.Tx != nil {
					return b.Tx
				}
				return b.DB
			},
			ExecRetry: func(ctx context.Context, q sqlstore.Queryer, query string, args ...any) (sql.Result, error) {
				return execWithBusyRetry(ctx, q, query, args...)
			},
			WrapStore: func(b *sqlstore.Base) store.MetadataStore {
				return &Store{Base: b, path: s.path, stmts: s.stmts}
			},
		},
	}

	if err := sqlstore.RunMigrations(ctx, db, false, beginMigrationTx); err != nil {
		_ = db.Close()
		return store.SanitizeDSNError(fmt.Errorf("run migrations: %w", err), s.path)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return store.SanitizeDSNError(fmt.Errorf("ping sqlite: %w", err), s.path)
	}
	return nil
}

func buildDSN(path string) (string, error) {
	if path == ":memory:" {
		path = "file::memory:"
	} else if !strings.HasPrefix(path, "file:") {
		path = "file:" + url.PathEscape(path)
	}
	u, err := url.Parse(path)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("_txlock", "immediate")
	q.Del("_fk")
	q.Del("_busy_timeout")
	q.Del("_journal")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "journal_mode(WAL)")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func sqliteFilePath(path string) string {
	if path == ":memory:" || strings.HasPrefix(path, "file::memory:") {
		return ""
	}
	if !strings.HasPrefix(path, "file:") {
		return path
	}
	u, err := url.Parse(path)
	if err != nil || u.Host != "" {
		return ""
	}
	if u.Path != "" {
		return u.Path
	}
	return u.Opaque
}

// Close closes the underlying database connection and cached statements.
func (s *Store) Close() error {
	if s.Base == nil || s.DB == nil {
		return nil
	}
	var stmtErr error
	if s.stmts != nil {
		stmtErr = s.stmts.close()
	}
	return errors.Join(stmtErr, s.DB.Close())
}
