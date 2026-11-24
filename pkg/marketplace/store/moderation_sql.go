package store

import (
	"context"
	"database/sql"
	"fmt"
)

func ReadResourceModeration(ctx context.Context, q ManagedSQLQueries, marketplace MarketplaceID) (map[ResourceCoordinate]ResourceModeration, error) {
	rows, err := q.QueryContext(ctx, `SELECT m.registry_id, m.kind, m.name,
		CASE WHEN ro.content_digest IS NULL THEN NULL ELSE m.accepted_content_digest END,
		CASE WHEN ro.content_digest IS NULL THEN NULL ELSE m.accepted_evidence_digest END,
		m.rejected
		FROM resource_moderation m
		LEFT JOIN current_resource_occurrences ro
		  ON ro.marketplace_id=m.marketplace_id AND ro.registry_id=m.registry_id
		 AND ro.kind=m.kind AND ro.name=m.name
		 AND ro.content_digest=m.accepted_content_digest
		WHERE m.marketplace_id=$1`, marketplace)
	if err != nil {
		return nil, fmt.Errorf("read resource moderation: %w", err)
	}
	defer func() { _ = rows.Close() }()

	moderation := make(map[ResourceCoordinate]ResourceModeration)
	for rows.Next() {
		var coordinate ResourceCoordinate
		var acceptedContent, acceptedEvidence sql.NullString
		var decision ResourceModeration
		if err := rows.Scan(&coordinate.Registry, &coordinate.Kind, &coordinate.Name,
			&acceptedContent, &acceptedEvidence, &decision.Rejected); err != nil {
			return nil, fmt.Errorf("scan resource moderation: %w", err)
		}
		coordinate.Marketplace = marketplace
		if acceptedContent.Valid {
			decision.AcceptedContentDigest = RevisionDigest(acceptedContent.String)
			decision.AcceptedEvidenceDigest = acceptedEvidence.String
		}
		moderation[coordinate] = decision
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read resource moderation rows: %w", err)
	}
	return moderation, nil
}
