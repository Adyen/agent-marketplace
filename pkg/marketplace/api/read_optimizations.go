package api

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

type marketplaceReadStore interface {
	OwnsMarketplaceReadStore(store.MetadataStore) bool
	SearchBrowseResourceRevisions(context.Context, store.ResourceSearchFilter) ([]store.AssessedResourceRevision, error)
	ListResourceRevisionsByContentDigests(context.Context, store.MarketplaceID, []store.RevisionDigest) ([]store.AssessedResourceRevision, error)
	ListLatestResourceRevisions(context.Context, store.MarketplaceID, []store.ResourceCoordinate) ([]store.AssessedResourceRevision, error)
}

func (s *Server) marketplaceReadStore() marketplaceReadStore {
	if reads, ok := s.meta.(marketplaceReadStore); ok && reads.OwnsMarketplaceReadStore(s.meta) {
		return reads
	}
	return nil
}

func (s *Server) appendManifestOwners(ctx context.Context, owners []store.AssessedResourceRevision, digests []store.RevisionDigest) ([]store.AssessedResourceRevision, error) {
	if reads := s.marketplaceReadStore(); reads != nil {
		for batch := range slices.Chunk(digests, 500) {
			revisions, err := reads.ListResourceRevisionsByContentDigests(ctx, s.mpID, batch)
			if err != nil {
				return nil, err
			}
			owners = append(owners, revisions...)
		}
	} else {
		for _, digest := range digests {
			revisions, err := s.meta.ListResourceRevisionsByContentDigest(ctx, s.mpID, digest)
			if err != nil {
				return nil, err
			}
			owners = append(owners, revisions...)
		}
	}
	return owners, nil
}

func (s *Server) visibleRelationCandidates(ctx context.Context, rows []store.RequirementCandidate, allowPlace bool) (visible []bool, err error) {
	if len(rows) == 0 {
		return nil, nil
	}
	started := time.Now()
	defer func() { s.metrics.observeRead("relation_visibility", started, err) }()
	visible = make([]bool, len(rows))
	coords := make([]store.ResourceCoordinate, len(rows))
	for i, row := range rows {
		coords[i] = store.ResourceCoordinate{Marketplace: s.mpID, Registry: row.Registry, Kind: row.Kind, Name: row.Name}
	}
	if reads := s.marketplaceReadStore(); reads != nil {
		revisions, err := reads.ListLatestResourceRevisions(ctx, s.mpID, coords)
		if err == nil {
			byCoordinate := make(map[store.ResourceCoordinate]store.AssessedResourceRevision, len(revisions))
			for _, revision := range revisions {
				byCoordinate[revision.Coordinate] = revision
			}
			for i, coord := range coords {
				if rev, ok := byCoordinate[coord]; ok {
					visible[i] = s.visibleRevision(ctx, coord, rev, allowPlace)
				}
			}
			return visible, nil
		}
		// A later corrupt assessment must not override an earlier visible unknown.
		// Only a batch with multiple trailing unknowns needs ordered reads to decide.
		if !errors.Is(err, store.ErrInvalidReadResult) || len(rows) < 2 || rows[len(rows)-2].Requires != "" {
			return nil, err
		}
	}
	for i, coord := range coords {
		visible[i], err = s.resourceVisible(ctx, coord, allowPlace)
		if err != nil {
			return nil, err
		}
		if visible[i] && rows[i].Requires == "" {
			break
		}
	}
	return visible, nil
}
