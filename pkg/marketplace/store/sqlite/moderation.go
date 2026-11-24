package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

var _ store.ResourceModerationAvailabilityStore = (*Store)(nil)

func (s *Store) ListResourceModeration(ctx context.Context, marketplace store.MarketplaceID) (map[store.ResourceCoordinate]store.ResourceModeration, error) {
	return store.ReadResourceModeration(ctx, s.q, marketplace)
}

func (s *Store) ListCurrentResourceModeration(ctx context.Context, marketplace store.MarketplaceID, registry store.RegistryID) ([]store.ResourceModerationReview, error) {
	if _, err := s.GetRegistry(ctx, registry); err != nil {
		return nil, err
	}
	query := `SELECT ` + assessedResourceColumns + `
		FROM resource_revisions rr
		` + assessmentJoins + headOccurrenceJoins + revocationJoins + `
		WHERE rr.marketplace_id=? AND rr.registry_id=?
		ORDER BY rr.kind, rr.name`
	resources, err := s.queryAssessedResources(ctx, query, marketplace, registry)
	if err != nil {
		return nil, err
	}
	reviews := make([]store.ResourceModerationReview, 0, len(resources))
	for _, resource := range resources {
		moderation, err := s.getResourceModeration(ctx, resource.Coordinate)
		if err != nil {
			return nil, err
		}
		review := store.NewResourceModerationReview(resource, moderation)
		reviews = append(reviews, review)
	}
	return reviews, nil
}

func (s *Store) ApplyResourceModeration(ctx context.Context, coordinate store.ResourceCoordinate, action store.ResourceModerationAction, reviewToken string) (store.ResourceModerationReview, error) {
	var updated store.ResourceModerationReview
	err := s.withTx(ctx, func(tx *Store) error {
		if err := tx.advanceCatalogVersion(ctx); err != nil {
			return err
		}
		resource, err := tx.currentResourceForModeration(ctx, coordinate)
		if err != nil {
			return err
		}
		moderation, err := tx.getResourceModeration(ctx, coordinate)
		if err != nil {
			return err
		}
		current := store.NewResourceModerationReview(resource, moderation)
		if current.ReviewToken != reviewToken {
			return store.ErrStaleResourceReview
		}
		moderation, err = moderation.Apply(action, resource.ContentDigest, current.EvidenceDigest)
		if err != nil {
			return err
		}
		if err := tx.putResourceModeration(ctx, coordinate, moderation); err != nil {
			return err
		}
		updated = store.NewResourceModerationReview(resource, moderation)
		return nil
	})
	return updated, err
}

func (s *Store) currentResourceForModeration(ctx context.Context, coordinate store.ResourceCoordinate) (store.AssessedResourceRevision, error) {
	query := `SELECT ` + assessedResourceColumns + `
		FROM resource_revisions rr
		JOIN registries src ON src.id=rr.registry_id` + assessmentJoins + headOccurrenceJoins + revocationJoins + `
		WHERE rr.marketplace_id=? AND rr.registry_id=? AND rr.kind=? AND rr.name=?`
	return s.scanAssessedResource(s.q.QueryRowContext(ctx, query,
		coordinate.Marketplace, coordinate.Registry, coordinate.Kind, coordinate.Name))
}

func (s *Store) getResourceModeration(ctx context.Context, coordinate store.ResourceCoordinate) (store.ResourceModeration, error) {
	var moderation store.ResourceModeration
	var contentDigest, evidenceDigest sql.NullString
	err := s.q.QueryRowContext(ctx, `SELECT accepted_content_digest, accepted_evidence_digest, rejected
		FROM resource_moderation
		WHERE marketplace_id=? AND registry_id=? AND kind=? AND name=?`,
		coordinate.Marketplace, coordinate.Registry, coordinate.Kind, coordinate.Name,
	).Scan(&contentDigest, &evidenceDigest, &moderation.Rejected)
	if errors.Is(err, sql.ErrNoRows) {
		return moderation, nil
	}
	if err != nil {
		return store.ResourceModeration{}, err
	}
	moderation.AcceptedContentDigest = store.RevisionDigest(contentDigest.String)
	moderation.AcceptedEvidenceDigest = evidenceDigest.String
	return moderation, nil
}

func (s *Store) putResourceModeration(ctx context.Context, coordinate store.ResourceCoordinate, moderation store.ResourceModeration) error {
	_, err := s.q.ExecContext(ctx, `INSERT INTO resource_moderation
		(marketplace_id, registry_id, kind, name, accepted_content_digest, accepted_evidence_digest, rejected)
		VALUES (?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), ?)
		ON CONFLICT(marketplace_id, registry_id, kind, name) DO UPDATE SET
			accepted_content_digest=excluded.accepted_content_digest,
			accepted_evidence_digest=excluded.accepted_evidence_digest,
			rejected=excluded.rejected`,
		coordinate.Marketplace, coordinate.Registry, coordinate.Kind, coordinate.Name,
		moderation.AcceptedContentDigest, moderation.AcceptedEvidenceDigest, moderation.Rejected)
	return err
}
