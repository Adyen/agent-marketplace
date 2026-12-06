package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	sharedobservation "github.com/Adyen/agent-marketplace/pkg/marketplace/store/internal/observation"
)

// -- Registry occurrences & heads --

func (b *Base) GetRegistryOccurrence(ctx context.Context, registry store.RegistryID, commit string) (store.RegistryOccurrence, error) {
	return b.scanRegistryOccurrence(b.Q.QueryRowContext(ctx,
		`SELECT registry_id, ref, roots, revision_commit, manifest_digest, acquisition,
		        mirrored_artifact_digest, source_origin, occurred_at
		 FROM all_registry_occurrences WHERE registry_id=$1 AND revision_commit=$2
		 ORDER BY CASE WHEN occurrence_key LIKE 'legacy:%' THEN 0 ELSE 1 END, occurred_at DESC, occurrence_key DESC LIMIT 1`,
		registry, commit,
	))
}

func (b *Base) scanRegistryOccurrence(sc rowScanner) (store.RegistryOccurrence, error) {
	var occ store.RegistryOccurrence
	var mirrored, sourceOrigin sql.NullString
	var rootsJSON string
	var occurred int64
	err := sc.Scan(
		&occ.RegistryID, &occ.Ref, &rootsJSON, &occ.Commit, &occ.RegistryRevisionManifestDigest,
		&occ.Acquisition, &mirrored, &sourceOrigin, &occurred,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return store.RegistryOccurrence{}, store.ErrNotFound
	}
	if err != nil {
		return store.RegistryOccurrence{}, err
	}
	if err := unmarshalJSON([]byte(rootsJSON), &occ.Roots); err != nil {
		return store.RegistryOccurrence{}, fmt.Errorf("unmarshal occurrence roots: %w", err)
	}
	occ.MirroredArtifactDigest = store.ArchiveDigest(mirrored.String)
	occ.SourceOrigin = sourceOrigin.String
	occ.OccurredAt = microToTime(occurred)
	return occ, nil
}

func (b *Base) PutRegistryOccurrence(ctx context.Context, occ store.RegistryOccurrence) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		occ = store.NormalizeRegistryOccurrence(occ)
		if err := occ.Acquisition.Validate(); err != nil {
			return err
		}
		if occ.OccurredAt.IsZero() {
			occ.OccurredAt = time.Now().UTC()
		}
		mirrored := string(occ.MirroredArtifactDigest)
		roots := occ.Roots
		if roots == nil {
			roots = []store.RegistryRoot{}
		}
		rootsJSON, err := marshalJSON(roots)
		if err != nil {
			return err
		}
		result, err := tx.execRetry(ctx,
			`INSERT INTO registry_occurrences
			 (registry_id, ref, roots, revision_commit, manifest_digest, acquisition, mirrored_artifact_digest, source_origin, occurred_at)
			 VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''), NULLIF($8, ''), $9)
			 ON CONFLICT (registry_id, revision_commit) DO NOTHING`,
			occ.RegistryID, occ.Ref, rootsJSON, occ.Commit, occ.RegistryRevisionManifestDigest,
			occ.Acquisition, mirrored, occ.SourceOrigin, timeToMicro(occ.OccurredAt),
		)
		if err != nil {
			return err
		}
		inserted, err := result.RowsAffected()
		if err != nil {
			return err
		}
		changed := inserted > 0
		existing, err := tx.GetRegistryOccurrence(ctx, occ.RegistryID, occ.Commit)
		if err != nil {
			return err
		}
		core := existing
		core.SourceOrigin = occ.SourceOrigin
		if !occ.Equal(core) {
			repaired := core
			repaired.MirroredArtifactDigest = occ.MirroredArtifactDigest
			repaired.RegistryRevisionManifestDigest = occ.RegistryRevisionManifestDigest
			if !occ.Equal(repaired) {
				return fmt.Errorf("%w: registry occurrence %q already has different immutable fields", store.ErrConflict, occ.Commit)
			}
			if _, err := tx.Q.ExecContext(ctx, `UPDATE registry_occurrences SET manifest_digest=$1, mirrored_artifact_digest=NULLIF($2, '')
				WHERE registry_id=$3 AND revision_commit=$4`,
				occ.RegistryRevisionManifestDigest, mirrored, occ.RegistryID, occ.Commit); err != nil {
				return err
			}
			slog.WarnContext(ctx, "registry occurrence archive evidence repaired",
				"registry", occ.RegistryID, "commit", occ.Commit,
				"old_archive_digest", existing.MirroredArtifactDigest, "new_archive_digest", occ.MirroredArtifactDigest,
				"old_manifest_digest", existing.RegistryRevisionManifestDigest, "new_manifest_digest", occ.RegistryRevisionManifestDigest)
			existing.MirroredArtifactDigest = occ.MirroredArtifactDigest
			existing.RegistryRevisionManifestDigest = occ.RegistryRevisionManifestDigest
			changed = true
		}
		if existing.SourceOrigin != "" && occ.SourceOrigin != "" && existing.SourceOrigin != occ.SourceOrigin {
			return fmt.Errorf("%w: registry occurrence %q already has different source origin", store.ErrConflict, occ.Commit)
		}
		if existing.SourceOrigin == "" && occ.SourceOrigin != "" {
			result, err := tx.Q.ExecContext(ctx, `UPDATE registry_occurrences SET source_origin=$1 WHERE registry_id=$2 AND revision_commit=$3 AND source_origin IS NULL`, occ.SourceOrigin, occ.RegistryID, occ.Commit)
			if err != nil {
				return err
			}
			updated, err := result.RowsAffected()
			if err != nil {
				return err
			}
			changed = changed || updated > 0
		}
		result, err = tx.Q.ExecContext(ctx, `INSERT INTO registry_heads (registry_id, revision_commit) VALUES ($1, $2) ON CONFLICT (registry_id) DO NOTHING`, occ.RegistryID, occ.Commit)
		if err != nil {
			return err
		}
		inserted, err = result.RowsAffected()
		if err != nil {
			return err
		}
		changed = changed || inserted > 0
		if !changed {
			return nil
		}
		return tx.advanceCatalogVersion(ctx)
	})
}

func (b *Base) FenceRegistryPublication(ctx context.Context, req store.RegistryRevisionPublication) (bool, error) {
	var current bool
	err := b.WithBaseTx(ctx, func(tx *Base) error {
		if tx.Dialect.Postgres {
			if _, err := tx.Q.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1)::bigint)`, "agent-marketplace:registry-head:"+req.Occurrence.RegistryID.String()); err != nil {
				return err
			}
		}
		var err error
		current, err = store.FenceRegistryPublication(ctx, tx.Q, tx.selfStore(), req)
		return err
	})
	return current, err
}

func (b *Base) SetRegistryHead(ctx context.Context, registry store.RegistryID, commit, expectedCommit string) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		selectQuery := `SELECT revision_commit FROM registry_heads WHERE registry_id=$1`
		if tx.Dialect.Postgres {
			if _, err := tx.Q.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1)::bigint)`, "agent-marketplace:registry-head:"+registry.String()); err != nil {
				return err
			}
			selectQuery += ` FOR UPDATE`
		}
		var current string
		err := tx.Q.QueryRowContext(ctx, selectQuery, registry).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			if expectedCommit != "" {
				return fmt.Errorf("%w: registry %q head changed", store.ErrConflict, registry)
			}
			if _, err := tx.Q.ExecContext(ctx, `INSERT INTO registry_heads (registry_id, revision_commit) VALUES ($1, $2)`, registry, commit); err != nil {
				return err
			}
			return tx.advanceCatalogVersion(ctx)
		}
		if err != nil {
			return err
		}
		if current == commit {
			return nil
		}
		if current != expectedCommit {
			return fmt.Errorf("%w: registry %q head changed from %q to %q", store.ErrConflict, registry, expectedCommit, current)
		}
		result, err := tx.Q.ExecContext(ctx, `UPDATE registry_heads SET revision_commit=$1 WHERE registry_id=$2 AND revision_commit=$3`, commit, registry, expectedCommit)
		if err != nil {
			return err
		}
		updated, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if updated != 1 {
			return fmt.Errorf("%w: registry %q head changed", store.ErrConflict, registry)
		}
		return tx.advanceCatalogVersion(ctx)
	})
}

func (b *Base) LatestRegistryOccurrence(ctx context.Context, registry store.RegistryID) (store.RegistryOccurrence, error) {
	return b.scanRegistryOccurrence(b.Q.QueryRowContext(ctx,
		`SELECT so.registry_id, so.ref, so.roots, so.revision_commit, so.manifest_digest, so.acquisition,
		        so.mirrored_artifact_digest, so.source_origin, so.occurred_at
		 FROM effective_registry_heads sh JOIN all_registry_occurrences so
		   ON so.registry_id=sh.registry_id AND so.occurrence_key=sh.occurrence_key
		 WHERE sh.registry_id=$1`, registry))
}

// -- Collection revisions --

func (b *Base) GetCollectionRevision(ctx context.Context, id string) (store.CollectionRevision, error) {
	return b.scanCollectionRevision(b.Q.QueryRowContext(ctx,
		`SELECT id, registry_id, manifest_digest, members, includes, created_at FROM collection_revisions WHERE id=$1`, id))
}

func (b *Base) scanCollectionRevision(sc rowScanner) (store.CollectionRevision, error) {
	var cr store.CollectionRevision
	var membersJSON, includesJSON string
	var created int64
	err := sc.Scan(&cr.ID, &cr.RegistryID, &cr.ManifestDigest, &membersJSON, &includesJSON, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return store.CollectionRevision{}, store.ErrNotFound
	}
	if err != nil {
		return store.CollectionRevision{}, err
	}
	cr.CreatedAt = microToTime(created)
	if err := unmarshalJSON([]byte(membersJSON), &cr.Members); err != nil {
		return store.CollectionRevision{}, fmt.Errorf("unmarshal members: %w", err)
	}
	if err := unmarshalJSON([]byte(includesJSON), &cr.Includes); err != nil {
		return store.CollectionRevision{}, fmt.Errorf("unmarshal includes: %w", err)
	}
	return cr, nil
}

func (b *Base) PutCollectionRevision(ctx context.Context, cr store.CollectionRevision) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		if cr.CreatedAt.IsZero() {
			cr.CreatedAt = time.Now().UTC()
		}
		membersJSON, err := marshalJSON(cr.Members)
		if err != nil {
			return err
		}
		includesJSON, err := marshalJSON(cr.Includes)
		if err != nil {
			return err
		}
		result, err := tx.Q.ExecContext(ctx,
			`INSERT INTO collection_revisions (id, registry_id, manifest_digest, members, includes, created_at)
			 VALUES ($1, $2, $3, $4, $5, $6)
			 ON CONFLICT (id) DO NOTHING`,
			cr.ID, cr.RegistryID, cr.ManifestDigest, membersJSON, includesJSON, timeToMicro(cr.CreatedAt),
		)
		if err != nil {
			return err
		}
		existing, err := tx.GetCollectionRevision(ctx, cr.ID)
		if err != nil {
			return err
		}
		if !cr.Equal(existing) {
			legacy := existing
			legacy.Includes = cr.Includes
			if len(existing.Includes) == 0 && len(cr.Includes) > 0 && cr.Equal(legacy) {
				update, err := tx.Q.ExecContext(ctx, `UPDATE collection_revisions SET includes=$1 WHERE id=$2 AND includes='[]'`, includesJSON, cr.ID)
				if err != nil {
					return err
				}
				updated, err := update.RowsAffected()
				if err != nil {
					return err
				}
				if updated == 1 {
					if err := tx.advanceCatalogVersion(ctx); err != nil {
						return err
					}
					existing, err = tx.GetCollectionRevision(ctx, cr.ID)
					if err != nil {
						return err
					}
				}
			}
			if !cr.Equal(existing) {
				return fmt.Errorf("%w: collection revision %q already has different immutable metadata", store.ErrConflict, cr.ID)
			}
		}
		inserted, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if inserted == 0 {
			return nil
		}
		return tx.advanceCatalogVersion(ctx)
	})
}

func (b *Base) ListCollectionRevisions(ctx context.Context, registry store.RegistryID) ([]store.CollectionRevision, error) {
	rows, err := b.Q.QueryContext(ctx,
		`SELECT id, registry_id, manifest_digest, members, includes, created_at
		 FROM collection_revisions WHERE registry_id=$1 ORDER BY created_at DESC`, registry)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []store.CollectionRevision
	for rows.Next() {
		cr, err := b.scanCollectionRevision(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, cr)
	}
	return out, rows.Err()
}

// -- Revocations --

func (b *Base) GetRevocation(ctx context.Context, kind store.RevocationKind, targetID string) (store.Revocation, error) {
	return b.scanRevocation(b.Q.QueryRowContext(ctx,
		`SELECT kind, target_id, reason, applied_at FROM revocations WHERE kind=$1 AND target_id=$2`, kind, targetID))
}

func (b *Base) scanRevocation(sc rowScanner) (store.Revocation, error) {
	var r store.Revocation
	var applied int64
	err := sc.Scan(&r.Kind, &r.TargetID, &r.Reason, &applied)
	if errors.Is(err, sql.ErrNoRows) {
		return store.Revocation{}, store.ErrNotFound
	}
	if err != nil {
		return store.Revocation{}, err
	}
	r.AppliedAt = microToTime(applied)
	return r, nil
}

func (b *Base) PutRevocation(ctx context.Context, r store.Revocation) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		if r.AppliedAt.IsZero() {
			r.AppliedAt = time.Now().UTC()
		}
		_, err := tx.Q.ExecContext(ctx,
			`INSERT INTO revocations (kind, target_id, reason, applied_at)
			 VALUES ($1, $2, $3, $4)
			 ON CONFLICT (kind, target_id) DO UPDATE SET
			   reason = EXCLUDED.reason, applied_at = EXCLUDED.applied_at`,
			r.Kind, r.TargetID, r.Reason, timeToMicro(r.AppliedAt),
		)
		if err != nil {
			return err
		}
		return tx.advanceCatalogVersion(ctx)
	})
}

func (b *Base) DeleteRevocation(ctx context.Context, kind store.RevocationKind, targetID string) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		result, err := tx.Q.ExecContext(ctx, `DELETE FROM revocations WHERE kind=$1 AND target_id=$2`, kind, targetID)
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil || changed == 0 {
			return err
		}
		return tx.advanceCatalogVersion(ctx)
	})
}

func (b *Base) ListRevocations(ctx context.Context, kind store.RevocationKind) ([]store.Revocation, error) {
	rows, err := b.Q.QueryContext(ctx,
		`SELECT kind, target_id, reason, applied_at FROM revocations WHERE kind=$1 ORDER BY applied_at DESC`, kind)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []store.Revocation
	for rows.Next() {
		r, err := b.scanRevocation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// -- Jobs --

func (b *Base) GetJob(ctx context.Context, id store.JobID) (store.Job, error) {
	var j store.Job
	var lease sql.NullInt64
	var idempotencyKey, workerID sql.NullString
	var created, updated int64
	err := b.Q.QueryRowContext(ctx,
		`SELECT id, kind, payload, status, lease_until, attempt, max_attempts, backoff,
		        idempotency_key, worker_id, created_at, updated_at
		 FROM jobs WHERE id=$1`, id,
	).Scan(
		&j.ID, &j.Kind, &j.Payload, &j.Status, &lease, &j.Attempt, &j.MaxAttempts, &j.Backoff,
		&idempotencyKey, &workerID, &created, &updated,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return store.Job{}, store.ErrNotFound
	}
	if err != nil {
		return store.Job{}, err
	}
	if lease.Valid {
		j.LeaseUntil = microToTime(lease.Int64)
	}
	j.IdempotencyKey = idempotencyKey.String
	j.WorkerID = workerID.String
	j.CreatedAt = microToTime(created)
	j.UpdatedAt = microToTime(updated)
	j.Payload = append([]byte(nil), j.Payload...)
	return j, nil
}

func (b *Base) EnqueueJob(ctx context.Context, job store.Job) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		if job.ID == "" {
			job.ID = store.JobID(generateID())
		}
		if job.Status == "" {
			job.Status = store.JobStatusPending
		}
		if job.MaxAttempts <= 0 {
			job.MaxAttempts = 1
		}
		now := time.Now().UTC()
		if job.CreatedAt.IsZero() {
			job.CreatedAt = now
		}
		if job.UpdatedAt.IsZero() {
			job.UpdatedAt = now
		}
		if job.Payload == nil {
			job.Payload = []byte{}
		}
		if job.IdempotencyKey != "" {
			var existing string
			err := tx.Q.QueryRowContext(ctx, "SELECT id FROM jobs WHERE kind=$1 AND idempotency_key=$2", job.Kind, job.IdempotencyKey).Scan(&existing)
			if err == nil {
				return fmt.Errorf("%w: idempotency key %q already used by job %s", store.ErrConflict, job.IdempotencyKey, existing)
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		_, err := tx.Q.ExecContext(ctx,
			`INSERT INTO jobs (id, kind, payload, status, lease_until, attempt, max_attempts,
			  backoff, idempotency_key, worker_id, created_at, updated_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
			job.ID, job.Kind, job.Payload, job.Status, timeToMicro(job.LeaseUntil), job.Attempt,
			job.MaxAttempts, int64(job.Backoff), job.IdempotencyKey, job.WorkerID,
			timeToMicro(job.CreatedAt), timeToMicro(job.UpdatedAt),
		)
		if err != nil {
			return fmt.Errorf("insert job: %w", err)
		}
		return nil
	})
}

func (b *Base) LeaseJob(ctx context.Context, kind, workerID string, leaseDuration time.Duration) (store.Job, error) {
	var leased store.Job
	err := b.WithBaseTx(ctx, func(tx *Base) error {
		for i := 0; i < 100; i++ {
			nowMicro := timeToMicro(time.Now().UTC())
			var id store.JobID
			err := tx.Q.QueryRowContext(ctx,
				`SELECT id FROM jobs
				 WHERE kind=$1 AND attempt < max_attempts
				   AND (status=$2 OR status=$3 OR (status=$4 AND lease_until <= $5))
				   AND (lease_until IS NULL OR lease_until <= $6)
				 ORDER BY created_at ASC, id ASC LIMIT 1`,
				kind, store.JobStatusPending, store.JobStatusFailed, store.JobStatusLeased, nowMicro, nowMicro,
			).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				return store.ErrNotFound
			}
			if err != nil {
				return err
			}
			leased, err = tx.leaseJobByID(ctx, id, workerID, leaseDuration)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return err
		}
		return store.ErrNotFound
	})
	return leased, err
}

func (b *Base) LeaseJobByID(ctx context.Context, id store.JobID, workerID string, leaseDuration time.Duration) (store.Job, error) {
	var leased store.Job
	err := b.WithBaseTx(ctx, func(tx *Base) error {
		var err error
		leased, err = tx.leaseJobByID(ctx, id, workerID, leaseDuration)
		return err
	})
	return leased, err
}

func (b *Base) leaseJobByID(ctx context.Context, id store.JobID, workerID string, leaseDuration time.Duration) (store.Job, error) {
	now := time.Now().UTC()
	nowMicro := timeToMicro(now)
	res, err := b.Q.ExecContext(ctx,
		`UPDATE jobs SET status=$1, worker_id=$2, lease_until=$3, attempt=attempt+1, updated_at=$4
		 WHERE id=$5 AND attempt < max_attempts
		   AND (status=$6 OR status=$7 OR (status=$8 AND lease_until <= $9))
		   AND (lease_until IS NULL OR lease_until <= $10)`,
		store.JobStatusLeased, workerID, timeToMicro(now.Add(leaseDuration)), nowMicro,
		id, store.JobStatusPending, store.JobStatusFailed, store.JobStatusLeased, nowMicro, nowMicro,
	)
	if err != nil {
		return store.Job{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return store.Job{}, err
	}
	if n == 0 {
		return store.Job{}, store.ErrNotFound
	}
	return b.GetJob(ctx, id)
}

func (b *Base) leaseError(ctx context.Context, id store.JobID, sentinel error) error {
	_, err := b.GetJob(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return store.ErrNotFound
	}
	if err != nil {
		return err
	}
	return sentinel
}

func (b *Base) ExtendLease(ctx context.Context, id store.JobID, workerID string, d time.Duration) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		now := time.Now().UTC()
		nowMicro := timeToMicro(now)
		res, err := tx.Q.ExecContext(ctx,
			`UPDATE jobs SET lease_until=$1, updated_at=$2
			 WHERE id=$3 AND worker_id=$4 AND status=$5 AND lease_until > $6`,
			timeToMicro(now.Add(d)), nowMicro, id, workerID, store.JobStatusLeased, nowMicro,
		)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return tx.leaseError(ctx, id, store.ErrLeaseExpired)
		}
		return nil
	})
}

func (b *Base) ReleaseJob(ctx context.Context, id store.JobID, workerID string) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		nowMicro := timeToMicro(time.Now().UTC())
		res, err := tx.Q.ExecContext(ctx,
			`UPDATE jobs SET status=$1, worker_id=NULL, lease_until=NULL,
			     attempt=CASE WHEN attempt > 0 THEN attempt-1 ELSE 0 END, updated_at=$2
			 WHERE id=$3 AND worker_id=$4 AND status=$5 AND lease_until > $6`,
			store.JobStatusPending, nowMicro, id, workerID, store.JobStatusLeased, nowMicro,
		)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return tx.leaseError(ctx, id, store.ErrLeaseExpired)
		}
		return nil
	})
}

func (b *Base) CompleteJob(ctx context.Context, id store.JobID, workerID string) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		nowMicro := timeToMicro(time.Now().UTC())
		res, err := tx.Q.ExecContext(ctx,
			`UPDATE jobs SET status=$1, worker_id=NULL, lease_until=NULL, updated_at=$2
			 WHERE id=$3 AND worker_id=$4 AND status=$5 AND lease_until > $6`,
			store.JobStatusCompleted, nowMicro, id, workerID, store.JobStatusLeased, nowMicro,
		)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return tx.leaseError(ctx, id, store.ErrLeaseExpired)
		}
		return nil
	})
}

func (b *Base) FailJob(ctx context.Context, id store.JobID, workerID string, backoff time.Duration) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		now := time.Now().UTC()
		nowMicro := timeToMicro(now)
		retryAt := nowMicro
		if backoff > 0 {
			retryAt = timeToMicro(now.Add(backoff))
		}
		res, err := tx.Q.ExecContext(ctx,
			`UPDATE jobs SET status=$1, worker_id=NULL, lease_until=$2, backoff=$3, updated_at=$4
			 WHERE id=$5 AND worker_id=$6 AND status=$7 AND lease_until > $8`,
			store.JobStatusFailed, retryAt, int64(backoff), nowMicro,
			id, workerID, store.JobStatusLeased, nowMicro,
		)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return tx.leaseError(ctx, id, store.ErrLeaseExpired)
		}
		job, err := tx.GetJob(ctx, id)
		if err != nil {
			return err
		}
		if job.Attempt >= job.MaxAttempts {
			_, err = tx.Q.ExecContext(ctx, `UPDATE registry_observations SET
				version=version+1, active_refresh_job_id='', active_refresh_trigger=''
				WHERE active_refresh_job_id=$1`, id)
		}
		return err
	})
}

// -- Integrity --

func (b *Base) CheckIntegrity(ctx context.Context, blobs store.BlobStore) error {
	rows, err := b.Q.QueryContext(ctx,
		`SELECT DISTINCT archive_digest AS digest, 0 AS inspection FROM resource_revisions WHERE archive_digest IS NOT NULL AND archive_digest != ''
		UNION
		 SELECT DISTINCT manifest_digest AS digest, 0 AS inspection FROM all_registry_occurrences WHERE manifest_digest IS NOT NULL AND manifest_digest != ''
		UNION
		 SELECT DISTINCT mirrored_artifact_digest AS digest, 0 AS inspection FROM all_registry_occurrences WHERE mirrored_artifact_digest IS NOT NULL AND mirrored_artifact_digest != ''
		UNION
		 SELECT DISTINCT manifest_digest AS digest, 0 AS inspection FROM collection_revisions WHERE manifest_digest IS NOT NULL AND manifest_digest != ''
		UNION
		 SELECT DISTINCT inspection_manifest_digest AS digest, 1 AS inspection FROM resource_assessments WHERE inspection_manifest_digest IS NOT NULL AND inspection_manifest_digest != ''`,
	)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var digest string
		var inspection int
		if err := rows.Scan(&digest, &inspection); err != nil {
			return err
		}
		exists, err := blobs.Exists(ctx, store.ArchiveDigest(digest))
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("%w: %s", store.ErrBlobMissing, digest)
		}
		if inspection == 1 {
			if err := store.CheckInspectionBlobs(ctx, blobs, store.RevisionDigest(digest)); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}

// -- Registry observations & host budgets --

func (b *Base) CreateRegistryObservation(ctx context.Context, obs store.RegistryObservation) (store.RegistryObservation, error) {
	var created store.RegistryObservation
	err := b.WithBaseTx(ctx, func(tx *Base) error {
		if obs.RegistryID == "" {
			return fmt.Errorf("registry observation requires registry id")
		}
		result, err := tx.Q.ExecContext(ctx, `INSERT INTO registry_observations (`+sharedobservation.Columns+`)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19)
			ON CONFLICT (registry_id) DO NOTHING`,
			obs.RegistryID, 1, obs.ObservedCommit, timeToMicro(obs.ObservedAt), obs.ProbeStatus,
			obs.ProbeError, timeToMicro(obs.NextProbeAt), timeToMicro(obs.NextReconcileAt),
			obs.ConsecutiveProbeFailures, obs.WorkLeaseOwner, obs.WorkLeaseEpoch,
			timeToMicro(obs.WorkLeaseUntil), obs.DesiredCommit, obs.DesiredGeneration,
			obs.ActiveRefreshJobID, obs.ActiveRefreshTrigger, obs.SuccessfulCommit,
			obs.SuccessfulGeneration, timeToMicro(obs.LastSuccessfulIndexAt))
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("%w: registry observation %q already exists", store.ErrConflict, obs.RegistryID)
		}
		created, err = tx.GetRegistryObservation(ctx, obs.RegistryID)
		return err
	})
	return created, err
}

func (b *Base) GetRegistryObservation(ctx context.Context, id store.RegistryID) (store.RegistryObservation, error) {
	return sharedobservation.Scan(b.Q.QueryRowContext(ctx, `SELECT `+sharedobservation.Columns+` FROM registry_observations WHERE registry_id=$1`, id))
}

func (b *Base) UpdateRegistryObservation(ctx context.Context, expectedVersion uint64, next store.RegistryObservation) (store.RegistryObservation, error) {
	var updated store.RegistryObservation
	err := b.WithBaseTx(ctx, func(tx *Base) error {
		result, err := tx.Q.ExecContext(ctx, `UPDATE registry_observations SET
			version=version+1, observed_commit=$1, observed_at=$2, probe_status=$3, probe_error=$4,
			next_probe_at=$5, next_reconcile_at=$6, consecutive_probe_failures=$7, desired_commit=$8,
			desired_generation=$9, successful_commit=$10, successful_generation=$11, last_successful_index_at=$12
			WHERE registry_id=$13 AND version=$14`,
			next.ObservedCommit, timeToMicro(next.ObservedAt), next.ProbeStatus, next.ProbeError,
			timeToMicro(next.NextProbeAt), timeToMicro(next.NextReconcileAt), next.ConsecutiveProbeFailures,
			next.DesiredCommit, next.DesiredGeneration, next.SuccessfulCommit, next.SuccessfulGeneration,
			timeToMicro(next.LastSuccessfulIndexAt), next.RegistryID, expectedVersion)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			if _, err := tx.GetRegistryObservation(ctx, next.RegistryID); errors.Is(err, store.ErrNotFound) {
				return err
			} else if err != nil {
				return err
			}
			return fmt.Errorf("%w: registry observation %q changed", store.ErrConflict, next.RegistryID)
		}
		updated, err = tx.GetRegistryObservation(ctx, next.RegistryID)
		return err
	})
	return updated, err
}

func (b *Base) DeleteRegistryObservation(ctx context.Context, id store.RegistryID) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		result, err := tx.Q.ExecContext(ctx, `DELETE FROM registry_observations WHERE registry_id=$1`, id)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return store.ErrNotFound
		}
		return nil
	})
}

func (b *Base) ListDueRegistryObservations(ctx context.Context, now time.Time, limit int) ([]store.RegistryObservation, error) {
	if limit <= 0 {
		return []store.RegistryObservation{}, nil
	}
	nowMicro := timeToMicro(now)
	collate := `BINARY`
	if b.Dialect.Postgres {
		collate = `"C"`
	}
	rows, err := b.Q.QueryContext(ctx, `SELECT `+sharedobservation.Columns+` FROM registry_observations
		WHERE (next_probe_at=0 OR next_probe_at<=$1 OR next_reconcile_at=0 OR next_reconcile_at<=$1)
		AND work_lease_until<=$1
		ORDER BY CASE WHEN next_probe_at=0 OR next_reconcile_at=0 THEN 0
			WHEN next_probe_at<next_reconcile_at THEN next_probe_at ELSE next_reconcile_at END,
			registry_id COLLATE `+collate+` LIMIT $2`, nowMicro, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]store.RegistryObservation, 0)
	for rows.Next() {
		obs, err := sharedobservation.Scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, obs)
	}
	return out, rows.Err()
}

func (b *Base) AcquireRegistryLease(ctx context.Context, id store.RegistryID, owner string, ttl time.Duration) (store.RegistryLease, error) {
	var lease store.RegistryLease
	err := b.WithBaseTx(ctx, func(tx *Base) error {
		if owner == "" || ttl <= 0 {
			return fmt.Errorf("registry lease requires owner and positive ttl")
		}
		now := time.Now().UTC()
		result, err := tx.Q.ExecContext(ctx, `UPDATE registry_observations SET
			version=version+1, work_lease_owner=$1, work_lease_epoch=work_lease_epoch+1, work_lease_until=$2
			WHERE registry_id=$3 AND (work_lease_owner='' OR work_lease_until<=$4)`,
			owner, timeToMicro(now.Add(ttl)), id, timeToMicro(now))
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			if _, err := tx.GetRegistryObservation(ctx, id); errors.Is(err, store.ErrNotFound) {
				return err
			} else if err != nil {
				return err
			}
			return fmt.Errorf("%w: registry lease held for %q", store.ErrConflict, id)
		}
		obs, err := tx.GetRegistryObservation(ctx, id)
		if err != nil {
			return err
		}
		lease = sharedobservation.Lease(obs)
		return nil
	})
	return lease, err
}

func (b *Base) RenewRegistryLease(ctx context.Context, id store.RegistryID, lease store.RegistryLease, ttl time.Duration) (store.RegistryLease, error) {
	var renewed store.RegistryLease
	err := b.WithBaseTx(ctx, func(tx *Base) error {
		if lease.Owner == "" || lease.Epoch == 0 || ttl <= 0 {
			return store.ErrLeaseExpired
		}
		now := time.Now().UTC()
		result, err := tx.Q.ExecContext(ctx, `UPDATE registry_observations SET
			version=version+1, work_lease_epoch=work_lease_epoch+1, work_lease_until=$1
			WHERE registry_id=$2 AND work_lease_owner=$3 AND work_lease_epoch=$4 AND work_lease_until>$5`,
			timeToMicro(now.Add(ttl)), id, lease.Owner, lease.Epoch, timeToMicro(now))
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			if _, err := tx.GetRegistryObservation(ctx, id); errors.Is(err, store.ErrNotFound) {
				return err
			} else if err != nil {
				return err
			}
			return store.ErrLeaseExpired
		}
		obs, err := tx.GetRegistryObservation(ctx, id)
		if err != nil {
			return err
		}
		renewed = sharedobservation.Lease(obs)
		return nil
	})
	return renewed, err
}

func (b *Base) ReleaseRegistryLease(ctx context.Context, id store.RegistryID, lease store.RegistryLease) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		result, err := tx.Q.ExecContext(ctx, `UPDATE registry_observations SET
			version=version+1, work_lease_owner='', work_lease_until=0
			WHERE registry_id=$1 AND work_lease_owner=$2 AND work_lease_epoch=$3 AND work_lease_until>$4`,
			id, lease.Owner, lease.Epoch, timeToMicro(time.Now().UTC()))
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			if _, err := tx.GetRegistryObservation(ctx, id); errors.Is(err, store.ErrNotFound) {
				return err
			} else if err != nil {
				return err
			}
			return store.ErrLeaseExpired
		}
		return nil
	})
}

func (b *Base) RequestRefresh(ctx context.Context, id store.RegistryID, request store.RefreshRequest) (store.RefreshDecision, error) {
	var decision store.RefreshDecision
	err := b.WithBaseTx(ctx, func(tx *Base) error {
		result, err := tx.Q.ExecContext(ctx, `UPDATE registry_observations SET version=version WHERE registry_id=$1`, id)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			if _, err := tx.GetRegistryObservation(ctx, id); errors.Is(err, store.ErrNotFound) {
				return err
			} else if err != nil {
				return err
			}
		}
		current, err := tx.GetRegistryObservation(ctx, id)
		if err != nil {
			return err
		}
		if current.ActiveRefreshJobID != "" {
			active, err := tx.GetJob(ctx, current.ActiveRefreshJobID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			if err == nil && current.DesiredCommit == request.Commit && current.DesiredGeneration == request.Generation && sharedobservation.JobActive(active, time.Now().UTC()) {
				decision = store.RefreshDecision{Job: active, Coalesced: true}
				return nil
			}
		}
		if _, err := tx.Q.ExecContext(ctx, `UPDATE registry_observations SET desired_commit=$1, desired_generation=$2 WHERE registry_id=$3`, request.Commit, request.Generation, id); err != nil {
			return err
		}
		if err := tx.EnqueueJob(ctx, request.Job); err != nil {
			return err
		}
		if _, err := tx.Q.ExecContext(ctx, `UPDATE registry_observations SET version=version+1, active_refresh_job_id=$1, active_refresh_trigger=$2 WHERE registry_id=$3`, request.Job.ID, request.Trigger, id); err != nil {
			return err
		}
		decision.Job, err = tx.GetJob(ctx, request.Job.ID)
		return err
	})
	return decision, err
}

func (b *Base) AcquireHostBudget(ctx context.Context, host, owner string, acquisition bool, limit store.HostBudgetLimit, ttl time.Duration) (store.HostBudgetLease, error) {
	var lease store.HostBudgetLease
	err := b.WithBaseTx(ctx, func(tx *Base) error {
		if host == "" || owner == "" || ttl <= 0 {
			return fmt.Errorf("host budget requires host, owner, and positive ttl")
		}
		if tx.Dialect.Postgres {
			if _, err := tx.Q.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1)::bigint)`, host); err != nil {
				return err
			}
		} else {
			if _, err := tx.Q.ExecContext(ctx, `UPDATE host_budget_leases SET host=host WHERE host=$1`, host); err != nil {
				return err
			}
		}
		now := time.Now().UTC()
		nowMicro := timeToMicro(now)
		var operations, acquisitions int
		sumExpr := `COALESCE(SUM(acquisition), 0)`
		if tx.Dialect.Postgres {
			sumExpr = `COALESCE(SUM(CASE WHEN acquisition THEN 1 ELSE 0 END), 0)`
		}
		if err := tx.Q.QueryRowContext(ctx, `SELECT COUNT(*), `+sumExpr+`
			FROM host_budget_leases WHERE host=$1 AND lease_until>$2`, host, nowMicro).Scan(&operations, &acquisitions); err != nil {
			return err
		}
		if operations >= limit.Operations || acquisition && acquisitions >= limit.Acquisitions {
			return fmt.Errorf("%w: host budget exhausted for %q", store.ErrConflict, host)
		}
		var epoch int64
		err := tx.Q.QueryRowContext(ctx, `SELECT epoch FROM host_budget_leases WHERE host=$1 AND owner=$2`, host, owner).Scan(&epoch)
		if errors.Is(err, sql.ErrNoRows) {
			epoch = 0
		} else if err != nil {
			return err
		}
		epoch++
		until := now.Add(ttl)
		_, err = tx.Q.ExecContext(ctx, `INSERT INTO host_budget_leases (host, owner, acquisition, epoch, lease_until)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (host, owner) DO UPDATE SET acquisition=EXCLUDED.acquisition, epoch=EXCLUDED.epoch, lease_until=EXCLUDED.lease_until`,
			host, owner, acquisition, epoch, timeToMicro(until))
		if err != nil {
			return err
		}
		lease = store.HostBudgetLease{Host: host, Owner: owner, Acquisition: acquisition, Epoch: uint64(epoch), Until: until}
		return nil
	})
	return lease, err
}

func (b *Base) ReleaseHostBudget(ctx context.Context, lease store.HostBudgetLease) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		result, err := tx.Q.ExecContext(ctx, `UPDATE host_budget_leases SET epoch=epoch+1, lease_until=0
			WHERE host=$1 AND owner=$2 AND acquisition=$3 AND epoch=$4 AND lease_until>$5`,
			lease.Host, lease.Owner, lease.Acquisition, lease.Epoch, timeToMicro(time.Now().UTC()))
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return store.ErrLeaseExpired
		}
		return nil
	})
}
