package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

const (
	sqliteMigrationTable   = "marketplace_metadata_v2_migrations"
	postgresMigrationTable = "marketplace_metadata_v2_schema_migrations"
	legacyMigrationTable   = "marketplace_schema_migrations"
)

// RunMigrations applies all pending metadata schema migrations for SQLite or
// PostgreSQL using exact per-dialect column types, indexes, and epoch checks.
func RunMigrations(ctx context.Context, db *sql.DB, postgres bool, beginTx func(context.Context, *sql.DB) (*sql.Tx, error)) error {
	if beginTx == nil {
		beginTx = func(ctx context.Context, db *sql.DB) (*sql.Tx, error) { return db.BeginTx(ctx, nil) }
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return err
	}
	rollback := func(err error) error {
		_ = tx.Rollback()
		return err
	}

	table := sqliteMigrationTable
	intType := "INTEGER"
	if postgres {
		table = postgresMigrationTable
		intType = "BIGINT"
		if _, err := tx.ExecContext(ctx,
			"SELECT pg_advisory_xact_lock(hashtext($1)::bigint)",
			"agent-marketplace:metadata-v2-schema-migrations",
		); err != nil {
			return rollback(fmt.Errorf("acquire migration lock: %w", err))
		}
		var legacy, current bool
		if err := tx.QueryRowContext(ctx, `SELECT to_regclass('marketplace_schema_migrations') IS NOT NULL,
			to_regclass($1) IS NOT NULL`, table).Scan(&legacy, &current); err != nil {
			return rollback(fmt.Errorf("inspect metadata schema epoch: %w", err))
		}
		if legacy && !current {
			return rollback(fmt.Errorf("legacy PostgreSQL metadata schema detected; create a fresh database or schema for the analyzer-independent metadata model"))
		}
	} else {
		var legacy bool
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name=$1)`,
			legacyMigrationTable,
		).Scan(&legacy); err != nil {
			return rollback(fmt.Errorf("inspect schema epoch: %w", err))
		}
		if legacy {
			return rollback(fmt.Errorf("incompatible legacy SQLite metadata schema %q; create a fresh database for the analyzer-independent metadata schema", legacyMigrationTable))
		}
	}

	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS `+table+` (
		version INTEGER PRIMARY KEY,
		applied_at `+intType+` NOT NULL
	)`); err != nil {
		return rollback(err)
	}

	for version, migration := range buildMigrations(postgres) {
		var applied bool
		if err := tx.QueryRowContext(ctx,
			"SELECT EXISTS (SELECT 1 FROM "+table+" WHERE version = $1)", version,
		).Scan(&applied); err != nil {
			return rollback(fmt.Errorf("check migration %d: %w", version, err))
		}
		if applied {
			continue
		}
		if _, err := tx.ExecContext(ctx, migration); err != nil {
			return rollback(fmt.Errorf("migration %d: %w", version, err))
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO "+table+" (version, applied_at) VALUES ($1, $2)",
			version, time.Now().UTC().Unix(),
		); err != nil {
			return rollback(fmt.Errorf("record migration %d: %w", version, err))
		}
	}
	return tx.Commit()
}

func buildMigrations(postgres bool) []string {
	intType, boolType, boolTrue, blobType := "INTEGER", "INTEGER", "1", "BLOB"
	regOccIdx := "CREATE INDEX idx_registry_occurrences_registry ON registry_occurrences(registry_id, occurred_at DESC, revision_commit DESC);"
	resRevContentIdx0 := "CREATE INDEX idx_resource_revisions_content ON resource_revisions(marketplace_id, content_digest);"
	resOccFK := ",\n    FOREIGN KEY (registry_id, revision_commit) REFERENCES registry_occurrences(registry_id, revision_commit)"
	resOccIdx := "CREATE INDEX idx_resource_occurrences_commit ON resource_occurrences(registry_id, revision_commit, marketplace_id, kind, name);\nCREATE INDEX idx_resource_occurrences_revision ON resource_occurrences(marketplace_id, registry_id, kind, name, content_digest);"
	assessRevIdx := "CREATE INDEX idx_resource_assessments_revision ON resource_assessments(marketplace_id, registry_id, kind, name, content_digest, assessed_at DESC);"
	digestIdx := "CREATE INDEX idx_current_assessments_content ON current_resource_assessments(marketplace_id, content_digest);"
	if postgres {
		intType, boolType, boolTrue, blobType = "BIGINT", "BOOLEAN", "true", "BYTEA"
		regOccIdx = "CREATE INDEX idx_registry_occurrences_registry ON registry_occurrences(registry_id, occurred_at);"
		resRevContentIdx0 = ""
		resOccFK = ""
		resOccIdx = "CREATE INDEX idx_resource_occurrences_head ON resource_occurrences(registry_id, revision_commit, kind, name);"
		assessRevIdx = ""
		digestIdx = "CREATE INDEX idx_resource_revisions_content ON resource_revisions(marketplace_id, content_digest);\n" + digestIdx
	}
	r := strings.NewReplacer(
		"{INT}", intType,
		"{BOOL}", boolType,
		"{TRUE}", boolTrue,
		"{BLOB}", blobType,
		"{REG_OCC_IDX}", regOccIdx,
		"{RES_REV_CONTENT_IDX0}", resRevContentIdx0,
		"{RES_OCC_FK}", resOccFK,
		"{RES_OCC_IDX}", resOccIdx,
		"{ASSESS_REV_IDX}", assessRevIdx,
	)
	return []string{
		r.Replace(migration0Tmpl),
		r.Replace(migration1Tmpl),
		`ALTER TABLE collection_revisions ADD COLUMN includes TEXT NOT NULL DEFAULT '[]';`,
		store.ManagedConfigurationSchema,
		store.PublicationSchema,
		store.BlobOwnershipMigration(postgres),
		store.ManagedRuntimeSchema,
		store.ManagedPreviewSchema,
		digestIdx,
		r.Replace(migrationRegistryObservationTmpl),
		`ALTER TABLE resource_assessments ADD COLUMN advisory_reports TEXT NOT NULL DEFAULT '[]';`,
		`ALTER TABLE resource_revisions ADD COLUMN requires TEXT;`,
		`ALTER TABLE resource_assessments ADD COLUMN host_package_identity TEXT;`,
	}
}

const migration0Tmpl = `
CREATE TABLE marketplaces (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    canonical_url TEXT NOT NULL,
    instance_metadata TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE registries (
    id TEXT PRIMARY KEY,
    slug TEXT NOT NULL,
    aliases TEXT NOT NULL DEFAULT '[]',
    origins TEXT NOT NULL DEFAULT '[]',
    ref TEXT NOT NULL,
    roots TEXT NOT NULL DEFAULT '[]',
    acquisition TEXT NOT NULL,
    publisher TEXT NOT NULL DEFAULT '{}',
    license TEXT,
    credentials_ref TEXT,
    policy_overrides TEXT NOT NULL DEFAULT '{}',
    listed {BOOL} NOT NULL DEFAULT {TRUE},
    refresh_status TEXT NOT NULL DEFAULT 'unknown',
    refresh_error TEXT,
    refreshed_at {INT} NOT NULL DEFAULT 0,
    created_at {INT} NOT NULL,
    updated_at {INT} NOT NULL
);
CREATE UNIQUE INDEX idx_registries_slug ON registries(slug);

CREATE TABLE resource_revisions (
    marketplace_id TEXT NOT NULL,
    registry_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    name TEXT NOT NULL,
    content_digest TEXT NOT NULL,
    archive_digest TEXT,
    license TEXT,
    description TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (marketplace_id, registry_id, kind, name, content_digest)
);
CREATE INDEX idx_resource_revisions_archive ON resource_revisions(marketplace_id, archive_digest);
{RES_REV_CONTENT_IDX0}

CREATE TABLE registry_occurrences (
    registry_id TEXT NOT NULL,
    ref TEXT NOT NULL,
    roots TEXT NOT NULL DEFAULT '[]',
    revision_commit TEXT NOT NULL,
    manifest_digest TEXT NOT NULL,
    acquisition TEXT NOT NULL,
    mirrored_artifact_digest TEXT,
    occurred_at {INT} NOT NULL,
    PRIMARY KEY (registry_id, revision_commit)
);
{REG_OCC_IDX}

CREATE TABLE registry_heads (
    registry_id TEXT PRIMARY KEY,
    revision_commit TEXT NOT NULL,
    FOREIGN KEY (registry_id, revision_commit) REFERENCES registry_occurrences(registry_id, revision_commit)
);

CREATE TABLE resource_occurrences (
    marketplace_id TEXT NOT NULL,
    registry_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    name TEXT NOT NULL,
    content_digest TEXT NOT NULL,
    revision_commit TEXT NOT NULL,
    manifest_digest TEXT NOT NULL,
    PRIMARY KEY (marketplace_id, registry_id, kind, name, content_digest, revision_commit),
    FOREIGN KEY (marketplace_id, registry_id, kind, name, content_digest) REFERENCES resource_revisions(marketplace_id, registry_id, kind, name, content_digest){RES_OCC_FK}
);
{RES_OCC_IDX}

CREATE TABLE resource_assessments (
    marketplace_id TEXT NOT NULL,
    registry_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    name TEXT NOT NULL,
    content_digest TEXT NOT NULL,
    assessment_digest TEXT NOT NULL,
    analyzer_version TEXT NOT NULL,
    policy_digest TEXT NOT NULL,
    decision TEXT NOT NULL,
    findings TEXT NOT NULL DEFAULT '[]',
    inspection_manifest_digest TEXT NOT NULL,
    assessed_at {INT} NOT NULL,
    PRIMARY KEY (marketplace_id, registry_id, kind, name, content_digest, assessment_digest),
    FOREIGN KEY (marketplace_id, registry_id, kind, name, content_digest) REFERENCES resource_revisions(marketplace_id, registry_id, kind, name, content_digest)
);
CREATE UNIQUE INDEX idx_resource_assessments_digest ON resource_assessments(assessment_digest);
{ASSESS_REV_IDX}

CREATE TABLE current_resource_assessments (
    marketplace_id TEXT NOT NULL,
    registry_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    name TEXT NOT NULL,
    content_digest TEXT NOT NULL,
    assessment_digest TEXT NOT NULL,
    PRIMARY KEY (marketplace_id, registry_id, kind, name, content_digest),
    FOREIGN KEY (marketplace_id, registry_id, kind, name, content_digest, assessment_digest) REFERENCES resource_assessments(marketplace_id, registry_id, kind, name, content_digest, assessment_digest)
);

CREATE TABLE collection_revisions (
    id TEXT PRIMARY KEY,
    registry_id TEXT NOT NULL,
    manifest_digest TEXT NOT NULL,
    members TEXT NOT NULL DEFAULT '[]',
    created_at {INT} NOT NULL
);
CREATE INDEX idx_collection_revisions_registry ON collection_revisions(registry_id);

CREATE TABLE revocations (
    kind TEXT NOT NULL,
    target_id TEXT NOT NULL,
    reason TEXT NOT NULL,
    applied_at {INT} NOT NULL,
    PRIMARY KEY (kind, target_id)
);
CREATE INDEX idx_revocations_kind_target ON revocations(kind, target_id);

CREATE TABLE jobs (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL,
    payload {BLOB} NOT NULL,
    status TEXT NOT NULL,
    lease_until {INT},
    attempt INTEGER NOT NULL DEFAULT 0,
    max_attempts INTEGER NOT NULL DEFAULT 1,
    backoff {INT} NOT NULL DEFAULT 0,
    idempotency_key TEXT,
    worker_id TEXT,
    created_at {INT} NOT NULL,
    updated_at {INT} NOT NULL
);
CREATE UNIQUE INDEX idx_jobs_idempotency ON jobs(kind, idempotency_key) WHERE idempotency_key <> '';
CREATE INDEX idx_jobs_lease ON jobs(status, lease_until, kind, attempt, max_attempts, created_at);
`

const migration1Tmpl = `
ALTER TABLE registry_occurrences ADD COLUMN source_origin TEXT;
ALTER TABLE resource_occurrences ADD COLUMN source_path TEXT;

CREATE TABLE catalog_versions (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    version {INT} NOT NULL
);
INSERT INTO catalog_versions (singleton, version) VALUES (1, 0);
`

const migrationRegistryObservationTmpl = `
CREATE TABLE registry_observations (
    registry_id TEXT PRIMARY KEY,
    version {INT} NOT NULL DEFAULT 1,
    observed_commit TEXT NOT NULL DEFAULT '',
    observed_at {INT} NOT NULL DEFAULT 0,
    probe_status TEXT NOT NULL DEFAULT '',
    probe_error TEXT NOT NULL DEFAULT '',
    next_probe_at {INT} NOT NULL DEFAULT 0,
    next_reconcile_at {INT} NOT NULL DEFAULT 0,
    consecutive_probe_failures INTEGER NOT NULL DEFAULT 0,
    work_lease_owner TEXT NOT NULL DEFAULT '',
    work_lease_epoch {INT} NOT NULL DEFAULT 0,
    work_lease_until {INT} NOT NULL DEFAULT 0,
    desired_commit TEXT NOT NULL DEFAULT '',
    desired_generation TEXT NOT NULL DEFAULT '',
    active_refresh_job_id TEXT NOT NULL DEFAULT '',
    active_refresh_trigger TEXT NOT NULL DEFAULT '',
    successful_commit TEXT NOT NULL DEFAULT '',
    successful_generation TEXT NOT NULL DEFAULT '',
    last_successful_index_at {INT} NOT NULL DEFAULT 0
);
CREATE INDEX idx_registry_observations_due ON registry_observations(next_probe_at, next_reconcile_at, registry_id);
CREATE INDEX idx_registry_observations_lease ON registry_observations(work_lease_until, registry_id);

CREATE TABLE host_budget_leases (
    host TEXT NOT NULL,
    owner TEXT NOT NULL,
    acquisition {BOOL} NOT NULL,
    epoch {INT} NOT NULL,
    lease_until {INT} NOT NULL,
    PRIMARY KEY (host, owner)
);
CREATE INDEX idx_host_budget_leases_expiry ON host_budget_leases(host, lease_until);
`
