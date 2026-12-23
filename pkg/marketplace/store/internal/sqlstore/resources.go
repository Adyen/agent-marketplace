package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

const resourceListColumns = `rr.marketplace_id, rr.registry_id, rr.kind, rr.name,
	rr.content_digest, rr.archive_digest, rr.license, rr.description`
const resourceValidationColumns = `
	ra.assessment_digest, ra.analyzer_version, ra.policy_digest, ra.decision,
	ra.findings, ra.advisory_reports, ra.inspection_manifest_digest, ra.assessed_at, ra.host_package_identity,
	ro.revision_commit, ro.manifest_digest`
const resourceRevocationColumns = `
	rv.kind, rv.target_id, rv.reason, rv.applied_at,
	rc.kind, rc.target_id, rc.reason, rc.applied_at,
	rg.kind, rg.target_id, rg.reason, rg.applied_at`
const assessedResourceColumns = resourceListColumns + `, COALESCE(rr.requires,''), ` + resourceValidationColumns + `, ro.source_path, ` + resourceRevocationColumns
const browseResourceColumns = resourceListColumns + `, '', ` + resourceValidationColumns + `, NULL, ` + resourceRevocationColumns

const assessmentJoins = `
	JOIN current_resource_assessments cra
	  ON cra.marketplace_id=rr.marketplace_id AND cra.registry_id=rr.registry_id
	 AND cra.kind=rr.kind AND cra.name=rr.name AND cra.content_digest=rr.content_digest
	JOIN resource_assessments ra
	  ON ra.marketplace_id=cra.marketplace_id AND ra.registry_id=cra.registry_id
	 AND ra.kind=cra.kind AND ra.name=cra.name AND ra.content_digest=cra.content_digest
	 AND ra.assessment_digest=cra.assessment_digest`

const revocationJoins = `
	LEFT JOIN revocations rv
	  ON rv.kind='revision'
	 AND rv.target_id=(rr.marketplace_id || '/' || rr.registry_id || '/' || rr.kind || '/' || rr.name || '@' || rr.content_digest)
	LEFT JOIN revocations rc
	  ON rc.kind='coordinate'
	 AND rc.target_id=(rr.marketplace_id || '/' || rr.registry_id || '/' || rr.kind || '/' || rr.name)
	LEFT JOIN revocations rg
	  ON rg.kind='registry' AND rg.target_id=rr.registry_id`

const pgLatestOccurrenceJoin = `
	JOIN LATERAL (
	  SELECT candidate.revision_commit, candidate.manifest_digest, candidate.source_path, so.occurred_at
	  FROM all_resource_occurrences candidate
	  LEFT JOIN all_registry_occurrences so
	    ON so.registry_id=candidate.registry_id AND so.occurrence_key=candidate.occurrence_key
	  WHERE candidate.marketplace_id=rr.marketplace_id AND candidate.registry_id=rr.registry_id
	    AND candidate.kind=rr.kind AND candidate.name=rr.name
	    AND candidate.content_digest=rr.content_digest
	  ORDER BY so.occurred_at DESC NULLS LAST, candidate.occurrence_key DESC
	  LIMIT 1
	) ro ON true`

const sqliteLatestOccurrenceJoin = `
	JOIN all_resource_occurrences ro
	  ON ro.marketplace_id=rr.marketplace_id AND ro.registry_id=rr.registry_id
	 AND ro.kind=rr.kind AND ro.name=rr.name AND ro.content_digest=rr.content_digest
	JOIN all_registry_occurrences so
	  ON so.registry_id=ro.registry_id AND so.occurrence_key=ro.occurrence_key
	 AND ro.occurrence_key = (
		SELECT ro2.occurrence_key
		FROM all_resource_occurrences ro2
		JOIN all_registry_occurrences so2
		  ON so2.registry_id=ro2.registry_id AND so2.occurrence_key=ro2.occurrence_key
		WHERE ro2.marketplace_id=rr.marketplace_id AND ro2.registry_id=rr.registry_id
		  AND ro2.kind=rr.kind AND ro2.name=rr.name AND ro2.content_digest=rr.content_digest
		ORDER BY so2.occurred_at DESC, ro2.occurrence_key DESC
		LIMIT 1
	)`

const headOccurrenceJoin = `
	JOIN current_resource_occurrences ro
	  ON ro.marketplace_id=rr.marketplace_id AND ro.registry_id=rr.registry_id
	 AND ro.kind=rr.kind AND ro.name=rr.name AND ro.content_digest=rr.content_digest`

const currentAssessedRevisionFrom = ` FROM resource_revisions rr` + headOccurrenceJoin + assessmentJoins

func (b *Base) assessedJoins() string {
	if b.Dialect.Postgres {
		return assessmentJoins + pgLatestOccurrenceJoin + revocationJoins
	}
	return assessmentJoins + sqliteLatestOccurrenceJoin + revocationJoins
}

func (b *Base) occurredOrderExpr() string {
	if b.Dialect.Postgres {
		return "ro.occurred_at DESC NULLS LAST"
	}
	return "so.occurred_at DESC"
}

func (b *Base) GetResourceRevision(ctx context.Context, coord store.ResourceCoordinate, digest store.RevisionDigest) (store.AssessedResourceRevision, error) {
	row := b.Q.QueryRowContext(ctx, `SELECT `+assessedResourceColumns+`
		FROM resource_revisions rr`+b.assessedJoins()+`
		WHERE rr.marketplace_id=$1 AND rr.registry_id=$2 AND rr.kind=$3 AND rr.name=$4 AND rr.content_digest=$5`,
		coord.Marketplace, coord.Registry, coord.Kind, coord.Name, digest)
	return b.scanAssessedResourceRevision(row)
}

func (b *Base) scanAssessedResourceRevision(sc rowScanner) (store.AssessedResourceRevision, error) {
	var out store.AssessedResourceRevision
	var archive, license, sourcePath sql.NullString
	var findings, advisoryReports string
	var assessedAt int64
	var binding sql.NullString
	var revKind, revTarget, revReason, coordKind, coordTarget, coordReason, regKind, regTarget, regReason sql.NullString
	var revAt, coordAt, regAt sql.NullInt64
	err := sc.Scan(
		&out.Coordinate.Marketplace, &out.Coordinate.Registry, &out.Coordinate.Kind, &out.Coordinate.Name,
		&out.ContentDigest, &archive, &license, &out.Description, &out.Requires,
		&out.Assessment.AssessmentDigest, &out.Assessment.AnalyzerVersion, &out.Assessment.PolicyDigest,
		&out.Assessment.Decision, &findings, &advisoryReports, &out.Assessment.InspectionManifestDigest, &assessedAt,
		&binding,
		&out.Occurrence.Commit, &out.Occurrence.ManifestDigest, &sourcePath,
		&revKind, &revTarget, &revReason, &revAt,
		&coordKind, &coordTarget, &coordReason, &coordAt,
		&regKind, &regTarget, &regReason, &regAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return store.AssessedResourceRevision{}, store.ErrNotFound
	}
	if err != nil {
		return store.AssessedResourceRevision{}, err
	}
	out.ArchiveDigest = store.ArchiveDigest(archive.String)
	out.License = license.String
	out.Assessment.Coordinate = out.Coordinate
	out.Assessment.ContentDigest = out.ContentDigest
	out.Assessment.AssessedAt = microToTime(assessedAt)
	if findings == "[]" {
		out.Assessment.Findings = []store.Finding{}
	} else if err := unmarshalJSON([]byte(findings), &out.Assessment.Findings); err != nil {
		return store.AssessedResourceRevision{}, fmt.Errorf("unmarshal assessment findings: %w: %w", store.ErrInvalidReadResult, err)
	}
	if err := store.RestoreAssessmentBinding(&out.Assessment, binding); err != nil {
		return store.AssessedResourceRevision{}, err
	}
	if out.Assessment.AdvisoryReports, err = store.DecodeAdvisoryReports(advisoryReports); err != nil {
		return store.AssessedResourceRevision{}, fmt.Errorf("%w: %w", store.ErrInvalidReadResult, err)
	}
	out.Occurrence.Coordinate = out.Coordinate
	out.Occurrence.ContentDigest = out.ContentDigest
	out.Occurrence.SourcePath = sourcePath.String
	for _, c := range []struct {
		kind, target, reason sql.NullString
		at                   sql.NullInt64
	}{
		{revKind, revTarget, revReason, revAt},
		{coordKind, coordTarget, coordReason, coordAt},
		{regKind, regTarget, regReason, regAt},
	} {
		if c.kind.Valid {
			out.Revocation = &store.Revocation{
				Kind: store.RevocationKind(c.kind.String), TargetID: c.target.String,
				Reason: c.reason.String, AppliedAt: microToTime(c.at.Int64),
			}
			break
		}
	}
	return out, nil
}

func (b *Base) getIntrinsicResourceRevision(ctx context.Context, coord store.ResourceCoordinate, digest store.RevisionDigest) (store.ResourceRevision, error) {
	var rev store.ResourceRevision
	var archive, license sql.NullString
	err := b.Q.QueryRowContext(ctx, `SELECT marketplace_id, registry_id, kind, name, content_digest,
		archive_digest, license, description, COALESCE(requires,'') FROM resource_revisions
		WHERE marketplace_id=$1 AND registry_id=$2 AND kind=$3 AND name=$4 AND content_digest=$5`,
		coord.Marketplace, coord.Registry, coord.Kind, coord.Name, digest).Scan(
		&rev.Coordinate.Marketplace, &rev.Coordinate.Registry, &rev.Coordinate.Kind, &rev.Coordinate.Name,
		&rev.ContentDigest, &archive, &license, &rev.Description, &rev.Requires)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ResourceRevision{}, store.ErrNotFound
	}
	if err != nil {
		return store.ResourceRevision{}, err
	}
	rev.ArchiveDigest = store.ArchiveDigest(archive.String)
	rev.License = license.String
	return rev, nil
}

func (b *Base) PutResourceRevision(ctx context.Context, rev store.ResourceRevision) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		rev.Description = store.BoundDescription(rev.Description)
		_, err := tx.Q.ExecContext(ctx, `INSERT INTO resource_revisions
			(marketplace_id, registry_id, kind, name, content_digest, archive_digest, license, description, requires)
			VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), NULLIF($7, ''), $8, NULLIF($9, ''))
			ON CONFLICT (marketplace_id, registry_id, kind, name, content_digest) DO NOTHING`,
			rev.Coordinate.Marketplace, rev.Coordinate.Registry, rev.Coordinate.Kind, rev.Coordinate.Name,
			rev.ContentDigest, string(rev.ArchiveDigest), rev.License, rev.Description, rev.Requires)
		if err != nil {
			return err
		}
		existing, err := tx.getIntrinsicResourceRevision(ctx, rev.Coordinate, rev.ContentDigest)
		if err != nil {
			return err
		}
		if existing != rev {
			repaired := existing
			repaired.ArchiveDigest = rev.ArchiveDigest
			fillRequires := existing.Requires == "" && rev.Requires != ""
			if fillRequires {
				repaired.Requires = rev.Requires
			}
			if repaired != rev {
				return fmt.Errorf("%w: resource revision %s@%s already has different immutable fields", store.ErrConflict, rev.Coordinate, rev.ContentDigest)
			}
			if _, err := tx.Q.ExecContext(ctx, `UPDATE resource_revisions SET archive_digest=NULLIF($1, '')
				WHERE marketplace_id=$2 AND registry_id=$3 AND kind=$4 AND name=$5 AND content_digest=$6`,
				string(rev.ArchiveDigest), rev.Coordinate.Marketplace, rev.Coordinate.Registry, rev.Coordinate.Kind,
				rev.Coordinate.Name, rev.ContentDigest); err != nil {
				return err
			}
			if fillRequires {
				if _, err := tx.Q.ExecContext(ctx, `UPDATE resource_revisions SET requires=$1
					WHERE marketplace_id=$2 AND registry_id=$3 AND kind=$4 AND name=$5 AND content_digest=$6 AND requires IS NULL`,
					rev.Requires, rev.Coordinate.Marketplace, rev.Coordinate.Registry, rev.Coordinate.Kind,
					rev.Coordinate.Name, rev.ContentDigest); err != nil {
					return err
				}
			}
			for _, digest := range []store.ArchiveDigest{existing.ArchiveDigest, rev.ArchiveDigest} {
				if digest == "" {
					continue
				}
				if _, err := tx.Q.ExecContext(ctx, `INSERT INTO blob_resource_owners
					(blob_kind,blob_digest,marketplace_id,registry_id,resource_kind,name,content_digest)
					VALUES ('archive',$1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`,
					string(digest), rev.Coordinate.Marketplace, rev.Coordinate.Registry, rev.Coordinate.Kind,
					rev.Coordinate.Name, rev.ContentDigest); err != nil {
					return err
				}
			}
			if existing.ArchiveDigest != rev.ArchiveDigest {
				slog.WarnContext(ctx, "resource revision archive digest repaired",
					"marketplace", rev.Coordinate.Marketplace, "registry", rev.Coordinate.Registry,
					"kind", rev.Coordinate.Kind, "name", rev.Coordinate.Name,
					"content_digest", rev.ContentDigest,
					"old_archive_digest", existing.ArchiveDigest, "new_archive_digest", rev.ArchiveDigest)
			}
			if fillRequires {
				slog.DebugContext(ctx, "resource revision requires filled",
					"marketplace", rev.Coordinate.Marketplace, "registry", rev.Coordinate.Registry,
					"kind", rev.Coordinate.Kind, "name", rev.Coordinate.Name,
					"content_digest", rev.ContentDigest)
			}
			return tx.advanceCatalogVersion(ctx)
		}
		return nil
	})
}

func (b *Base) PutResourceOccurrence(ctx context.Context, occurrence store.ResourceOccurrence) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		normalized, err := store.NormalizeResourceOccurrence(occurrence)
		if err != nil {
			return err
		}
		occurrence = normalized
		result, err := tx.Q.ExecContext(ctx, `INSERT INTO resource_occurrences
			(marketplace_id, registry_id, kind, name, content_digest, revision_commit, manifest_digest, source_path)
			VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''))
			ON CONFLICT (marketplace_id, registry_id, kind, name, content_digest, revision_commit) DO NOTHING`,
			occurrence.Coordinate.Marketplace, occurrence.Coordinate.Registry, occurrence.Coordinate.Kind,
			occurrence.Coordinate.Name, occurrence.ContentDigest, occurrence.Commit, occurrence.ManifestDigest, occurrence.SourcePath)
		if err != nil {
			return err
		}
		inserted, err := result.RowsAffected()
		if err != nil {
			return err
		}
		changed := inserted > 0
		var existing store.ResourceOccurrence
		var sourcePath sql.NullString
		err = tx.Q.QueryRowContext(ctx, `SELECT marketplace_id, registry_id, kind, name, content_digest,
			revision_commit, manifest_digest, source_path FROM resource_occurrences
			WHERE marketplace_id=$1 AND registry_id=$2 AND kind=$3 AND name=$4
			  AND content_digest=$5 AND revision_commit=$6`,
			occurrence.Coordinate.Marketplace, occurrence.Coordinate.Registry, occurrence.Coordinate.Kind,
			occurrence.Coordinate.Name, occurrence.ContentDigest, occurrence.Commit).Scan(
			&existing.Coordinate.Marketplace, &existing.Coordinate.Registry, &existing.Coordinate.Kind,
			&existing.Coordinate.Name, &existing.ContentDigest, &existing.Commit, &existing.ManifestDigest, &sourcePath)
		if err != nil {
			return err
		}
		existing.SourcePath = sourcePath.String
		core := existing
		core.SourcePath = occurrence.SourcePath
		if !occurrence.Equal(core) {
			repaired := core
			repaired.ManifestDigest = occurrence.ManifestDigest
			if !occurrence.Equal(repaired) {
				return fmt.Errorf("%w: resource occurrence %s@%s already has different immutable fields", store.ErrConflict, occurrence.Coordinate, occurrence.Commit)
			}
			if _, err := tx.Q.ExecContext(ctx, `UPDATE resource_occurrences SET manifest_digest=$1
				WHERE marketplace_id=$2 AND registry_id=$3 AND kind=$4 AND name=$5 AND content_digest=$6 AND revision_commit=$7`,
				occurrence.ManifestDigest, occurrence.Coordinate.Marketplace, occurrence.Coordinate.Registry,
				occurrence.Coordinate.Kind, occurrence.Coordinate.Name, occurrence.ContentDigest, occurrence.Commit); err != nil {
				return err
			}
			existing.ManifestDigest = occurrence.ManifestDigest
			changed = true
		}
		if existing.SourcePath != "" && occurrence.SourcePath != "" && existing.SourcePath != occurrence.SourcePath {
			return fmt.Errorf("%w: resource occurrence %s@%s already has a different source path", store.ErrConflict, occurrence.Coordinate, occurrence.Commit)
		}
		if existing.SourcePath == "" && occurrence.SourcePath != "" {
			result, err := tx.Q.ExecContext(ctx, `UPDATE resource_occurrences SET source_path=$1
				WHERE marketplace_id=$2 AND registry_id=$3 AND kind=$4 AND name=$5 AND content_digest=$6 AND revision_commit=$7 AND source_path IS NULL`,
				occurrence.SourcePath, occurrence.Coordinate.Marketplace, occurrence.Coordinate.Registry,
				occurrence.Coordinate.Kind, occurrence.Coordinate.Name, occurrence.ContentDigest, occurrence.Commit)
			if err != nil {
				return err
			}
			updated, err := result.RowsAffected()
			if err != nil {
				return err
			}
			changed = changed || updated > 0
		}
		if !changed {
			return nil
		}
		return tx.advanceCatalogVersion(ctx)
	})
}

func (b *Base) PutResourceAssessment(ctx context.Context, assessment store.ResourceAssessment) error {
	finalized, err := store.FinalizeResourceAssessment(assessment)
	if err != nil {
		return err
	}
	findings, err := marshalJSON(finalized.Findings)
	if err != nil {
		return err
	}
	var binding any
	if finalized.HostPackageIdentity != nil {
		encoded, err := marshalJSON(finalized.HostPackageIdentity)
		if err != nil {
			return err
		}
		binding = encoded
	}
	advisoryReports := "[]"
	if len(finalized.AdvisoryReports) > 0 {
		advisoryReports, err = marshalJSON(finalized.AdvisoryReports)
		if err != nil {
			return err
		}
	}
	_, err = b.Q.ExecContext(ctx, `INSERT INTO resource_assessments
		(marketplace_id, registry_id, kind, name, content_digest, assessment_digest,
		 analyzer_version, policy_digest, decision, findings, advisory_reports, inspection_manifest_digest, assessed_at, host_package_identity)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		ON CONFLICT (marketplace_id, registry_id, kind, name, content_digest, assessment_digest) DO NOTHING`,
		finalized.Coordinate.Marketplace, finalized.Coordinate.Registry, finalized.Coordinate.Kind,
		finalized.Coordinate.Name, finalized.ContentDigest, finalized.AssessmentDigest,
		finalized.AnalyzerVersion, finalized.PolicyDigest, finalized.Decision, findings,
		advisoryReports, finalized.InspectionManifestDigest, timeToMicro(finalized.AssessedAt), binding)
	if err != nil {
		return err
	}
	existing, err := b.getResourceAssessment(ctx, finalized.Coordinate, finalized.ContentDigest, finalized.AssessmentDigest)
	if err != nil {
		return err
	}
	if !existing.Equal(finalized) {
		return fmt.Errorf("%w: resource assessment %q already has different immutable metadata", store.ErrConflict, finalized.AssessmentDigest)
	}
	return nil
}

func (b *Base) getResourceAssessment(ctx context.Context, coord store.ResourceCoordinate, digest store.RevisionDigest, assessmentDigest store.AssessmentDigest) (store.ResourceAssessment, error) {
	return scanAssessment(b.Q.QueryRowContext(ctx, `SELECT marketplace_id, registry_id, kind, name, content_digest,
		assessment_digest, analyzer_version, policy_digest, decision, findings, advisory_reports, inspection_manifest_digest, assessed_at, host_package_identity
		FROM resource_assessments WHERE marketplace_id=$1 AND registry_id=$2 AND kind=$3 AND name=$4 AND content_digest=$5 AND assessment_digest=$6`,
		coord.Marketplace, coord.Registry, coord.Kind, coord.Name, digest, assessmentDigest))
}

func scanAssessment(sc rowScanner) (store.ResourceAssessment, error) {
	var assessment store.ResourceAssessment
	var findings, advisoryReports string
	var assessedAt int64
	var binding sql.NullString
	err := sc.Scan(&assessment.Coordinate.Marketplace, &assessment.Coordinate.Registry,
		&assessment.Coordinate.Kind, &assessment.Coordinate.Name, &assessment.ContentDigest,
		&assessment.AssessmentDigest, &assessment.AnalyzerVersion, &assessment.PolicyDigest,
		&assessment.Decision, &findings, &advisoryReports, &assessment.InspectionManifestDigest, &assessedAt, &binding)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ResourceAssessment{}, store.ErrNotFound
	}
	if err != nil {
		return store.ResourceAssessment{}, err
	}
	assessment.AssessedAt = microToTime(assessedAt)
	if err := unmarshalJSON([]byte(findings), &assessment.Findings); err != nil {
		return store.ResourceAssessment{}, fmt.Errorf("unmarshal assessment findings: %w", err)
	}
	if err := store.RestoreAssessmentBinding(&assessment, binding); err != nil {
		return store.ResourceAssessment{}, err
	}
	if assessment.AdvisoryReports, err = store.DecodeAdvisoryReports(advisoryReports); err != nil {
		return store.ResourceAssessment{}, err
	}
	return assessment, nil
}

func (b *Base) GetResourceAssessment(ctx context.Context, digest store.AssessmentDigest) (store.ResourceAssessment, error) {
	return scanAssessment(b.Q.QueryRowContext(ctx, `SELECT marketplace_id, registry_id, kind, name, content_digest,
		assessment_digest, analyzer_version, policy_digest, decision, findings, advisory_reports,
		inspection_manifest_digest, assessed_at, host_package_identity FROM resource_assessments WHERE assessment_digest=$1`, digest))
}

func (b *Base) SetCurrentResourceAssessment(ctx context.Context, assessment store.ResourceAssessment) error {
	return b.WithBaseTx(ctx, func(tx *Base) error {
		finalized, err := store.FinalizeResourceAssessment(assessment)
		if err != nil {
			return err
		}
		existing, err := tx.getResourceAssessment(ctx, finalized.Coordinate, finalized.ContentDigest, finalized.AssessmentDigest)
		if err != nil {
			return err
		}
		if !existing.Equal(finalized) {
			return fmt.Errorf("%w: current assessment does not match stored assessment %q", store.ErrConflict, finalized.AssessmentDigest)
		}
		if err := store.SelectCurrentAssessment(ctx, tx.Q, finalized); err != nil {
			return err
		}
		return tx.advanceCatalogVersion(ctx)
	})
}

func (b *Base) ListResourceAssessments(ctx context.Context, coord store.ResourceCoordinate, digest store.RevisionDigest) ([]store.ResourceAssessment, error) {
	rows, err := b.Q.QueryContext(ctx, `SELECT marketplace_id, registry_id, kind, name, content_digest,
		assessment_digest, analyzer_version, policy_digest, decision, findings, advisory_reports,
		inspection_manifest_digest, assessed_at, host_package_identity FROM resource_assessments
		WHERE marketplace_id=$1 AND registry_id=$2 AND kind=$3 AND name=$4 AND content_digest=$5
		ORDER BY assessed_at DESC, assessment_digest DESC`,
		coord.Marketplace, coord.Registry, coord.Kind, coord.Name, digest)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]store.ResourceAssessment, 0)
	for rows.Next() {
		assessment, err := scanAssessment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, assessment)
	}
	return out, rows.Err()
}

func (b *Base) ListResourceRevisions(ctx context.Context, coord store.ResourceCoordinate) ([]store.AssessedResourceRevision, error) {
	return b.queryAssessedResourceRevisions(ctx, `SELECT `+assessedResourceColumns+`
		FROM resource_revisions rr`+b.assessedJoins()+`
		WHERE rr.marketplace_id=$1 AND rr.registry_id=$2 AND rr.kind=$3 AND rr.name=$4
		ORDER BY `+b.occurredOrderExpr()+`, rr.content_digest DESC`,
		coord.Marketplace, coord.Registry, coord.Kind, coord.Name)
}

func (b *Base) ListResourceRevisionsByArchiveDigest(ctx context.Context, marketplace store.MarketplaceID, digest store.ArchiveDigest) ([]store.AssessedResourceRevision, error) {
	return b.queryAssessedResourceRevisions(ctx, `SELECT `+assessedResourceColumns+`
		FROM resource_revisions rr`+b.assessedJoins()+`
		WHERE rr.marketplace_id=$1 AND (rr.archive_digest=$2 OR EXISTS (
			SELECT 1 FROM blob_resource_owners bo
			WHERE bo.blob_kind='archive' AND bo.blob_digest=$3
			  AND bo.marketplace_id=rr.marketplace_id AND bo.registry_id=rr.registry_id
			  AND bo.resource_kind=rr.kind AND bo.name=rr.name AND bo.content_digest=rr.content_digest))
		ORDER BY rr.registry_id, rr.kind, rr.name, `+b.occurredOrderExpr()+`, rr.content_digest DESC`,
		marketplace, digest, digest)
}

func (b *Base) ListResourceArchiveDigests(ctx context.Context, marketplace store.MarketplaceID, after store.ArchiveDigest, limit int) ([]store.ArchiveDigest, error) {
	rows, err := b.Q.QueryContext(ctx, `SELECT DISTINCT archive_digest FROM resource_revisions
		WHERE marketplace_id=$1 AND archive_digest IS NOT NULL AND archive_digest<>'' AND archive_digest>$2
		ORDER BY archive_digest LIMIT $3`, marketplace, after, limit)
	if err != nil {
		return nil, fmt.Errorf("list archive digests: %w", err)
	}
	defer func() { _ = rows.Close() }()
	digests := make([]store.ArchiveDigest, 0, limit)
	for rows.Next() {
		var digest string
		if err := rows.Scan(&digest); err != nil {
			return nil, fmt.Errorf("scan archive digest: %w", err)
		}
		digests = append(digests, store.ArchiveDigest(digest))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate archive digests: %w", err)
	}
	return digests, nil
}

func (b *Base) ListResourceRevisionsByContentDigest(ctx context.Context, marketplace store.MarketplaceID, digest store.RevisionDigest) ([]store.AssessedResourceRevision, error) {
	return b.queryAssessedResourceRevisions(ctx, `SELECT `+assessedResourceColumns+`
		FROM resource_revisions rr`+b.assessedJoins()+`
		WHERE rr.marketplace_id=$1 AND rr.content_digest=$2
		ORDER BY rr.registry_id, rr.kind, rr.name`, marketplace, digest)
}

func (b *Base) OwnsMarketplaceReadStore(meta store.MetadataStore) bool {
	return meta == b.selfStore()
}

func (b *Base) ListResourceRevisionsByContentDigests(ctx context.Context, marketplace store.MarketplaceID, digests []store.RevisionDigest) ([]store.AssessedResourceRevision, error) {
	args := make([]any, 1, len(digests)+1)
	args[0] = marketplace
	params := make([]string, 0, len(digests))
	for _, digest := range digests {
		args = append(args, digest)
		params = append(params, fmt.Sprintf("$%d", len(args)))
	}
	return b.queryAssessedResourceRevisions(ctx, `SELECT `+assessedResourceColumns+`
		FROM resource_revisions rr`+b.assessedJoins()+`
		WHERE rr.marketplace_id=$1 AND rr.content_digest IN (`+strings.Join(params, ",")+`)
		ORDER BY rr.registry_id, rr.kind, rr.name`, args...)
}

func (b *Base) GetLatestResourceRevision(ctx context.Context, coord store.ResourceCoordinate) (store.AssessedResourceRevision, error) {
	row := b.Q.QueryRowContext(ctx, `SELECT `+assessedResourceColumns+`
		`+currentAssessedRevisionFrom+revocationJoins+`
		WHERE rr.marketplace_id=$1 AND rr.registry_id=$2 AND rr.kind=$3 AND rr.name=$4
		ORDER BY rr.content_digest DESC LIMIT 1`,
		coord.Marketplace, coord.Registry, coord.Kind, coord.Name)
	return b.scanAssessedResourceRevision(row)
}

func (b *Base) SearchResourceRevisions(ctx context.Context, filter store.ResourceSearchFilter) ([]store.AssessedResourceRevision, error) {
	return b.searchResourceRevisions(ctx, filter, assessedResourceColumns)
}

// SearchBrowseResourceRevisions omits fields not used on the unfiltered browse
// path. All matching revisions still go through the full assessment scan.
func (b *Base) SearchBrowseResourceRevisions(ctx context.Context, filter store.ResourceSearchFilter) ([]store.AssessedResourceRevision, error) {
	return b.searchResourceRevisions(ctx, filter, browseResourceColumns)
}

func (b *Base) searchResourceRevisions(ctx context.Context, filter store.ResourceSearchFilter, columns string) ([]store.AssessedResourceRevision, error) {
	args := []any{string(filter.Marketplace)}
	where := "rr.marketplace_id=$1 AND " + b.listedExpr()
	var registries []string
	for _, registry := range filter.RegistryValues() {
		if registry != "" {
			registries = append(registries, registry)
		}
	}
	if len(registries) > 0 {
		if b.Dialect.Postgres {
			clauses := make([]string, 0, len(registries))
			for _, registry := range registries {
				clauses = append(clauses, fmt.Sprintf("(rr.registry_id=$%d OR r.slug=$%d)", len(args)+1, len(args)+2))
				args = append(args, registry, registry)
			}
			where += " AND (" + strings.Join(clauses, " OR ") + ")"
		} else {
			encoded, err := json.Marshal(registries)
			if err != nil {
				return nil, err
			}
			where += fmt.Sprintf(" AND (rr.registry_id IN (SELECT value FROM json_each($%d)) OR r.slug IN (SELECT value FROM json_each($%d)))", len(args)+1, len(args)+2)
			args = append(args, string(encoded), string(encoded))
		}
	}
	if filter.Kind != "" {
		where += fmt.Sprintf(" AND rr.kind=$%d", len(args)+1)
		args = append(args, filter.Kind)
	}
	if filter.Query != "" {
		if b.Dialect.Postgres {
			where += fmt.Sprintf(" AND rr.name ILIKE $%d", len(args)+1)
			args = append(args, "%"+filter.Query+"%")
		} else {
			where += fmt.Sprintf(" AND instr(lower(rr.name), lower($%d)) > 0", len(args)+1)
			args = append(args, filter.Query)
		}
	}
	query := fmt.Sprintf(`SELECT %s FROM resource_revisions rr%s%s
		JOIN registries r ON r.id=rr.registry_id%s WHERE %s
		ORDER BY rr.registry_id, rr.kind, rr.name, rr.content_digest DESC`,
		columns, headOccurrenceJoin, assessmentJoins, revocationJoins, where)
	return b.queryAssessedResourceRevisions(ctx, query, args...)
}

func (b *Base) ListLatestResourceRevisions(ctx context.Context, marketplace store.MarketplaceID, coords []store.ResourceCoordinate) ([]store.AssessedResourceRevision, error) {
	args := make([]any, 1, 1+3*len(coords))
	args[0] = marketplace
	values := make([]string, 0, len(coords))
	for _, coord := range coords {
		n := len(args)
		values = append(values, fmt.Sprintf("($%d,$%d,$%d)", n+1, n+2, n+3))
		args = append(args, coord.Registry, coord.Kind, coord.Name)
	}
	return b.queryAssessedResourceRevisions(ctx, `WITH requested(registry_id, kind, name) AS (VALUES `+strings.Join(values, ",")+`),
	chosen AS MATERIALIZED (
		SELECT q.*, (SELECT rr.content_digest `+currentAssessedRevisionFrom+`
			WHERE rr.marketplace_id=$1 AND rr.registry_id=q.registry_id AND rr.kind=q.kind AND rr.name=q.name
			ORDER BY rr.content_digest DESC LIMIT 1) AS content_digest
		FROM requested q
	)
	SELECT `+assessedResourceColumns+` FROM chosen q
	CROSS JOIN resource_revisions rr`+headOccurrenceJoin+assessmentJoins+revocationJoins+`
	WHERE rr.marketplace_id=$1 AND rr.registry_id=q.registry_id AND rr.kind=q.kind AND rr.name=q.name AND rr.content_digest=q.content_digest`, args...)
}

func (b *Base) queryAssessedResourceRevisions(ctx context.Context, query string, args ...any) ([]store.AssessedResourceRevision, error) {
	rows, err := b.Q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]store.AssessedResourceRevision, 0)
	for rows.Next() {
		rev, err := b.scanAssessedResourceRevision(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rev)
	}
	return out, rows.Err()
}
