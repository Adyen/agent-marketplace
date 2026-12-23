package sqlstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

// Queryer captures the methods used from *sql.DB and *sql.Tx so that
// transaction-scoped stores can share the same implementation.
type Queryer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type rowScanner interface {
	Scan(dest ...any) error
}

// Dialect parameterizes the small set of SQLite vs PostgreSQL differences.
type Dialect struct {
	Postgres         bool
	CatalogBatchSize int
	WrapTxQueryer    func(tx *sql.Tx) Queryer
	UncachedQueryer  func(b *Base) Queryer
	ExecRetry        func(ctx context.Context, q Queryer, query string, args ...any) (sql.Result, error)
	WrapStore        func(b *Base) store.MetadataStore
}

// Base implements [store.MetadataStore] and its optional sub-interfaces for
// both SQLite and PostgreSQL backends.
type Base struct {
	DB      *sql.DB
	Q       Queryer
	Tx      *sql.Tx
	Dialect Dialect
	Self    store.MetadataStore
}

var (
	_ store.BlobOwnerStore                    = (*Base)(nil)
	_ store.BlobOwnerMaintenanceStore         = (*Base)(nil)
	_ store.ManagedConfigurationStore         = (*Base)(nil)
	_ store.ManagedPreviewStore               = (*Base)(nil)
	_ store.ManagedRefreshAttemptStore        = (*Base)(nil)
	_ store.PublicationStore                  = (*Base)(nil)
	_ store.ConditionalCatalogProjectionStore = (*Base)(nil)
)

func (b *Base) selfStore() store.MetadataStore {
	return b.Self
}

func (b *Base) uncached() Queryer {
	if b.Dialect.UncachedQueryer != nil {
		return b.Dialect.UncachedQueryer(b)
	}
	return b.Q
}

func (b *Base) execRetry(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if b.Dialect.ExecRetry != nil {
		return b.Dialect.ExecRetry(ctx, b.Q, query, args...)
	}
	return b.Q.ExecContext(ctx, query, args...)
}

func (b *Base) listedExpr() string {
	if b.Dialect.Postgres {
		return "r.listed"
	}
	return "r.listed=1"
}

func (b *Base) batchSize() int {
	if b.Dialect.CatalogBatchSize > 0 {
		return b.Dialect.CatalogBatchSize
	}
	return 200
}

func (b *Base) Close() error {
	if b.DB == nil {
		return nil
	}
	return b.DB.Close()
}

func (b *Base) PoolStats() sql.DBStats {
	if b.DB == nil {
		return sql.DBStats{}
	}
	return b.DB.Stats()
}

func (b *Base) WithTx(ctx context.Context, fn func(context.Context, store.MetadataStore) error) error {
	return b.WithBaseTx(ctx, func(tx *Base) error { return fn(ctx, tx.selfStore()) })
}

func (b *Base) WithBaseTx(ctx context.Context, fn func(*Base) error) error {
	if b.Tx != nil {
		return fn(b)
	}
	tx, err := b.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var q Queryer = tx
	if b.Dialect.WrapTxQueryer != nil {
		q = b.Dialect.WrapTxQueryer(tx)
	}
	txBase := &Base{DB: b.DB, Q: q, Tx: tx, Dialect: b.Dialect}
	if b.Dialect.WrapStore != nil {
		txBase.Self = b.Dialect.WrapStore(txBase)
	}
	if err := fn(txBase); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

func timeToMicro(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMicro()
}

func microToTime(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.UnixMicro(v).UTC()
}

func marshalJSON(v any) (string, error) {
	if v == nil {
		return "{}", nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func unmarshalJSON(data []byte, v any) error {
	if len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, v)
}

func generateID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("job-%d-%d", time.Now().UTC().UnixMicro(), time.Now().UTC().UnixNano())
	}
	return fmt.Sprintf("%d-%s", time.Now().UTC().UnixMicro(), hex.EncodeToString(raw[:]))
}

// -- Marketplace --

func (b *Base) GetMarketplace(ctx context.Context, id store.MarketplaceID) (store.Marketplace, error) {
	row := b.Q.QueryRowContext(ctx,
		"SELECT id, name, canonical_url, instance_metadata FROM marketplaces WHERE id=$1",
		id,
	)
	var m store.Marketplace
	var mdJSON string
	err := row.Scan(&m.ID, &m.Name, &m.CanonicalURL, &mdJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return store.Marketplace{}, store.ErrNotFound
	}
	if err != nil {
		return store.Marketplace{}, err
	}
	m.InstanceMetadata = make(map[string]any)
	if err := unmarshalJSON([]byte(mdJSON), &m.InstanceMetadata); err != nil {
		return store.Marketplace{}, fmt.Errorf("unmarshal instance_metadata: %w", err)
	}
	return m, nil
}

func (b *Base) PutMarketplace(ctx context.Context, m store.Marketplace) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		mdJSON, err := marshalJSON(m.InstanceMetadata)
		if err != nil {
			return err
		}
		_, err = tx.Q.ExecContext(ctx,
			`INSERT INTO marketplaces (id, name, canonical_url, instance_metadata)
			 VALUES ($1, $2, $3, $4)
			 ON CONFLICT (id) DO UPDATE SET
			   name = EXCLUDED.name,
			   canonical_url = EXCLUDED.canonical_url,
			   instance_metadata = EXCLUDED.instance_metadata`,
			m.ID, m.Name, m.CanonicalURL, mdJSON,
		)
		if err != nil {
			return err
		}
		return tx.advanceCatalogVersion(ctx)
	})
}

// -- Registries --

const registrySelectColumns = `id, slug, aliases, origins, ref, roots, acquisition, publisher,
	license, credentials_ref, policy_overrides, listed,
	refresh_status, refresh_error, refreshed_at, created_at, updated_at`

func (b *Base) GetRegistry(ctx context.Context, id store.RegistryID) (store.Registry, error) {
	return b.scanRegistry(b.Q.QueryRowContext(ctx, `SELECT `+registrySelectColumns+` FROM registries WHERE id=$1`, id))
}

func (b *Base) scanRegistry(sc rowScanner) (store.Registry, error) {
	var registry store.Registry
	var aliasesJSON, originsJSON, rootsJSON, publisherJSON, policyJSON string
	var refreshStatus string
	var refreshError sql.NullString
	var listed bool
	var created, updated, refreshedAt int64
	err := sc.Scan(
		&registry.ID, &registry.Slug, &aliasesJSON, &originsJSON, &registry.Ref, &rootsJSON,
		&registry.Acquisition, &publisherJSON, &registry.License, &registry.CredentialsRef,
		&policyJSON, &listed, &refreshStatus, &refreshError, &refreshedAt, &created, &updated,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return store.Registry{}, store.ErrNotFound
	}
	if err != nil {
		return store.Registry{}, err
	}
	registry.Listed = listed
	registry.RefreshStatus = store.RegistryRefreshStatus(refreshStatus)
	if refreshError.Valid {
		registry.RefreshError = refreshError.String
	}
	registry.RefreshedAt = microToTime(refreshedAt)
	registry.CreatedAt = microToTime(created)
	registry.UpdatedAt = microToTime(updated)
	for _, p := range []struct {
		data string
		v    any
	}{
		{aliasesJSON, &registry.Aliases},
		{originsJSON, &registry.Origins},
		{rootsJSON, &registry.Roots},
		{publisherJSON, &registry.Publisher},
		{policyJSON, &registry.PolicyOverrides},
	} {
		if p.data == "" {
			p.data = "{}"
		}
		if err := unmarshalJSON([]byte(p.data), p.v); err != nil {
			return store.Registry{}, fmt.Errorf("unmarshal registry field: %w", err)
		}
	}
	if registry.PolicyOverrides == nil {
		registry.PolicyOverrides = map[string]any{}
	}
	return registry, nil
}

func (b *Base) PutRegistry(ctx context.Context, registry store.Registry) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		if err := registry.Acquisition.Validate(); err != nil {
			return err
		}
		if registry.RefreshStatus == "" {
			registry.RefreshStatus = store.RegistryRefreshStatusUnknown
		}
		now := time.Now().UTC()
		if registry.CreatedAt.IsZero() {
			registry.CreatedAt = now
		}
		registry.UpdatedAt = now
		if registry.Aliases == nil {
			registry.Aliases = []string{}
		}
		aliasesJSON, err := marshalJSON(registry.Aliases)
		if err != nil {
			return err
		}
		originsJSON, err := marshalJSON(registry.Origins)
		if err != nil {
			return err
		}
		rootsJSON, err := marshalJSON(registry.Roots)
		if err != nil {
			return err
		}
		publisherJSON, err := marshalJSON(registry.Publisher)
		if err != nil {
			return err
		}
		policyJSON, err := marshalJSON(registry.PolicyOverrides)
		if err != nil {
			return err
		}
		_, err = tx.Q.ExecContext(ctx,
			`INSERT INTO registries
			 (id, slug, aliases, origins, ref, roots, acquisition, publisher,
			  license, credentials_ref, policy_overrides, listed,
			  refresh_status, refresh_error, refreshed_at, created_at, updated_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
			 ON CONFLICT (id) DO UPDATE SET
			   slug = EXCLUDED.slug, aliases = EXCLUDED.aliases, origins = EXCLUDED.origins,
			   ref = EXCLUDED.ref, roots = EXCLUDED.roots, acquisition = EXCLUDED.acquisition,
			   publisher = EXCLUDED.publisher, license = EXCLUDED.license,
			   credentials_ref = EXCLUDED.credentials_ref, policy_overrides = EXCLUDED.policy_overrides,
			   listed = EXCLUDED.listed, refresh_status = EXCLUDED.refresh_status,
			   refresh_error = EXCLUDED.refresh_error, refreshed_at = EXCLUDED.refreshed_at,
			   created_at = EXCLUDED.created_at, updated_at = EXCLUDED.updated_at`,
			registry.ID, registry.Slug, aliasesJSON, originsJSON, registry.Ref, rootsJSON,
			registry.Acquisition, publisherJSON, registry.License, registry.CredentialsRef,
			policyJSON, registry.Listed, string(registry.RefreshStatus), registry.RefreshError,
			timeToMicro(registry.RefreshedAt), timeToMicro(registry.CreatedAt), timeToMicro(registry.UpdatedAt),
		)
		if err != nil {
			return err
		}
		return tx.advanceCatalogVersion(ctx)
	})
}

func (b *Base) ListRegistries(ctx context.Context) ([]store.Registry, error) {
	where := "listed=1"
	if b.Dialect.Postgres {
		where = "listed=true"
	}
	rows, err := b.Q.QueryContext(ctx, `SELECT `+registrySelectColumns+` FROM registries WHERE `+where+` ORDER BY slug`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []store.Registry
	for rows.Next() {
		registry, err := b.scanRegistry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, registry)
	}
	return out, rows.Err()
}

func (b *Base) GetRegistryBySlug(ctx context.Context, slug string) (store.Registry, error) {
	query := `SELECT ` + registrySelectColumns + ` FROM registries WHERE slug=$1 OR EXISTS (SELECT 1 FROM json_each(aliases) WHERE value=$2)`
	if b.Dialect.Postgres {
		query = `SELECT ` + registrySelectColumns + ` FROM registries WHERE slug=$1 OR EXISTS (
			SELECT 1 FROM jsonb_array_elements_text(
				CASE jsonb_typeof(aliases::jsonb) WHEN 'array' THEN aliases::jsonb ELSE '[]'::jsonb END
			) AS value WHERE value=$2)`
	}
	return b.scanRegistry(b.Q.QueryRowContext(ctx, query, slug, slug))
}

func (b *Base) RegistryHistory(ctx context.Context, id store.RegistryID) ([]store.RegistryOccurrence, error) {
	rows, err := b.Q.QueryContext(ctx,
		fmt.Sprintf(`SELECT registry_id, ref, roots, revision_commit, manifest_digest, acquisition,
		        mirrored_artifact_digest, source_origin, occurred_at
		 FROM all_registry_occurrences WHERE registry_id=$1 ORDER BY occurred_at DESC, occurrence_key DESC
		 LIMIT %d`, store.MaxRegistryHistoryEntries),
		id,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]store.RegistryOccurrence, 0)
	for rows.Next() {
		occ, err := b.scanRegistryOccurrence(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, occ)
	}
	return out, rows.Err()
}

// -- Delegation to shared SQL helpers in store --

func (b *Base) ListBlobOwners(ctx context.Context, marketplace store.MarketplaceID, kind string, digest store.ArchiveDigest) ([]store.AssessedResourceRevision, []store.RegistryID, error) {
	var revisions []store.AssessedResourceRevision
	var registries []store.RegistryID
	err := b.WithBaseTx(ctx, func(tx *Base) error {
		var err error
		revisions, registries, err = store.ReadBlobOwners(ctx, tx.Q, tx.selfStore(), marketplace, kind, digest)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return revisions, registries, nil
}

func (b *Base) RecordPublicationBlobOwners(ctx context.Context, req store.RegistryRevisionPublication, uploads []store.BlobUpload) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		return store.RecordPublicationBlobOwnership(ctx, tx.Q, tx.selfStore(), req, uploads)
	})
}

func (b *Base) BackfillBlobOwners(ctx context.Context, blobs store.BlobStore, limit int) (store.BlobOwnerBackfillResult, error) {
	var result store.BlobOwnerBackfillResult
	err := b.WithBaseTx(ctx, func(tx *Base) error {
		var err error
		result, err = store.BackfillBlobOwnership(ctx, tx.Q, tx.selfStore(), blobs, limit)
		return err
	})
	if err != nil {
		return store.BlobOwnerBackfillResult{}, err
	}
	return result, nil
}

func (b *Base) FindManagedChange(ctx context.Context, id store.MarketplaceID, actor store.ManagedActor, operation, key string) (store.ManagedChange, error) {
	return store.ReadManagedChange(ctx, b.Q, id, actor, operation, key)
}

func (b *Base) CurrentManagedConfiguration(ctx context.Context, id store.MarketplaceID) (store.ManagedChange, error) {
	return store.ReadManagedConfiguration(ctx, b.Q, id)
}

func (b *Base) ManagedConfigurationHistory(ctx context.Context, id store.MarketplaceID, before int64, limit int) ([]store.ManagedChange, error) {
	return store.ReadManagedConfigurationHistory(ctx, b.Q, id, before, limit)
}

func (b *Base) ApplyManagedConfiguration(ctx context.Context, req store.ManagedChangeRequest) (store.ManagedChange, error) {
	var accepted store.ManagedChange
	err := b.WithBaseTx(ctx, func(tx *Base) error {
		var err error
		accepted, err = store.CommitManagedConfiguration(ctx, tx.Q, tx.selfStore(), req)
		return err
	})
	if err != nil {
		return store.ManagedChange{}, err
	}
	return accepted, nil
}

func (b *Base) CreateManagedPreview(ctx context.Context, preview store.ManagedPreview, job store.Job) (store.ManagedPreview, error) {
	var created store.ManagedPreview
	err := b.WithBaseTx(ctx, func(tx *Base) error {
		var err error
		created, err = store.InsertManagedPreview(ctx, tx.Q, tx.selfStore(), preview, job)
		return err
	})
	return created, err
}

func (b *Base) GetManagedPreview(ctx context.Context, marketplace store.MarketplaceID, id string) (store.ManagedPreview, error) {
	return store.ReadManagedPreview(ctx, b.Q, marketplace, id)
}

func (b *Base) UpdateManagedPreview(ctx context.Context, preview store.ManagedPreview) error {
	return b.WithBaseTx(ctx, func(tx *Base) error { return store.ReplaceManagedPreview(ctx, tx.Q, preview) })
}

func (b *Base) PruneManagedPreviews(ctx context.Context, marketplace store.MarketplaceID, before time.Time) error {
	return store.DeleteManagedPreviewsBefore(ctx, b.Q, marketplace, before)
}

func (b *Base) RecordManagedRefreshAttempt(ctx context.Context, fence store.ManagedFence, outcome string, publication store.PublicationID, failures ...store.ManagedRefreshFailure) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		return store.CommitManagedRefreshAttempt(ctx, tx.Q, tx.selfStore(), fence, outcome, publication, failures...)
	})
}

func (b *Base) ListManagedRefreshAttempts(ctx context.Context, query store.ManagedRefreshAttemptQuery) ([]store.ManagedRefreshAttempt, error) {
	return store.ReadManagedRefreshAttempts(ctx, b.Q, query)
}

func (b *Base) GetManagedRegistryRefreshState(ctx context.Context, marketplace store.MarketplaceID, registry store.RegistryID) (store.ManagedRegistryRefreshState, error) {
	var result store.ManagedRegistryRefreshState
	err := b.WithBaseTx(ctx, func(tx *Base) error {
		var err error
		result, err = store.ReadManagedRegistryRefreshState(ctx, tx.Q, tx.selfStore(), marketplace, registry)
		return err
	})
	if err != nil {
		return store.ManagedRegistryRefreshState{}, err
	}
	return result, nil
}

func (b *Base) GetManagedRefreshJob(ctx context.Context, marketplace store.MarketplaceID, id store.JobID) (store.ManagedRefreshJobView, error) {
	return store.ReadManagedRefreshJob(ctx, b.selfStore(), marketplace, id)
}

func (b *Base) PublishRegistryPublication(ctx context.Context, req store.RegistryRevisionPublication) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		return store.CommitRegistryPublication(ctx, tx.Q, tx.selfStore(), req)
	})
}

func (b *Base) GetRegistryPublication(ctx context.Context, registry store.RegistryID, id store.PublicationID) (store.RegistryPublication, error) {
	return store.ReadRegistryPublication(ctx, b.Q, registry, id)
}

func (b *Base) CurrentRegistryPublication(ctx context.Context, registry store.RegistryID) (store.RegistryPublication, error) {
	return store.ReadRegistryPublication(ctx, b.Q, registry, "")
}

func (b *Base) ResetRegistryCatalog(ctx context.Context, id store.RegistryID, dryRun bool) (map[string]int64, error) {
	var counts map[string]int64
	err := b.WithBaseTx(ctx, func(tx *Base) error {
		var err error
		counts, err = store.ResetRegistryCatalogSQL(ctx, tx.Q, id, dryRun)
		return err
	})
	if err != nil {
		return nil, err
	}
	return counts, nil
}

func (b *Base) ListCurrentRequirementCandidates(ctx context.Context, marketplace store.MarketplaceID, registry store.RegistryID) ([]store.RequirementCandidate, error) {
	rows, err := b.Q.QueryContext(ctx, `SELECT o.registry_id, r.slug, o.kind, o.name, o.content_digest, rr.requires
FROM current_resource_occurrences o
JOIN resource_revisions rr
  ON rr.marketplace_id = o.marketplace_id AND rr.registry_id = o.registry_id
 AND rr.kind = o.kind AND rr.name = o.name AND rr.content_digest = o.content_digest
JOIN registries r ON r.id = o.registry_id
WHERE o.marketplace_id = $1
  AND (o.registry_id = $2 OR r.listed = $3)
  AND (o.kind IN ('skill', 'command', 'subagent') OR o.kind LIKE '%/%')
  AND CASE WHEN rr.requires IS NULL THEN TRUE WHEN rr.requires = '[]' THEN FALSE
      ELSE replace(replace(replace(replace(rr.requires, ' ', ''), $4, ''), $5, ''), $6, '') <> '[]' END
ORDER BY r.slug, o.kind, o.name`, marketplace, registry, true, "\t", "\r", "\n")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]store.RequirementCandidate, 0)
	for rows.Next() {
		var candidate store.RequirementCandidate
		var requires sql.NullString
		if err := rows.Scan(&candidate.Registry, &candidate.RegistrySlug, &candidate.Kind, &candidate.Name, &candidate.ContentDigest, &requires); err != nil {
			return nil, err
		}
		candidate.Requires = requires.String
		out = append(out, candidate)
	}
	return out, rows.Err()
}

func (b *Base) GetCurrentOccurrenceRoots(ctx context.Context, coord store.ResourceCoordinate) (store.CurrentOccurrenceRoots, error) {
	rows, err := b.Q.QueryContext(ctx, `SELECT o.content_digest, o.source_path, ro.roots
FROM current_resource_occurrences o
JOIN all_registry_occurrences ro
  ON ro.registry_id = o.registry_id AND ro.occurrence_key = o.occurrence_key
WHERE o.marketplace_id = $1 AND o.registry_id = $2 AND o.kind = $3 AND o.name = $4`,
		coord.Marketplace, coord.Registry, coord.Kind, coord.Name)
	if err != nil {
		return store.CurrentOccurrenceRoots{}, err
	}
	defer func() { _ = rows.Close() }()
	var out store.CurrentOccurrenceRoots
	found := false
	for rows.Next() {
		if found {
			slog.DebugContext(ctx, "ambiguous current occurrence", "marketplace", coord.Marketplace, "registry", coord.Registry, "kind", coord.Kind, "name", coord.Name)
			return store.CurrentOccurrenceRoots{}, store.ErrAmbiguousOccurrence
		}
		var sourcePath sql.NullString
		var rootsJSON string
		if err := rows.Scan(&out.ContentDigest, &sourcePath, &rootsJSON); err != nil {
			return store.CurrentOccurrenceRoots{}, err
		}
		out.SourcePath = sourcePath.String
		if err := unmarshalJSON([]byte(rootsJSON), &out.Roots); err != nil {
			return store.CurrentOccurrenceRoots{}, err
		}
		found = true
	}
	if err := rows.Err(); err != nil {
		return store.CurrentOccurrenceRoots{}, err
	}
	if !found {
		return store.CurrentOccurrenceRoots{}, store.ErrNotFound
	}
	return out, nil
}
