package sqlite_test

import (
	"context"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/sqlite"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seedRevision(t *testing.T, s *sqlite.Store, name, description string) store.ResourceRevision {
	t.Helper()
	ctx := context.Background()
	rev := store.ResourceRevision{
		Coordinate:    store.ResourceCoordinate{Marketplace: "mp", Registry: "reg", Kind: "skill", Name: name},
		ContentDigest: store.RevisionDigest("sha256:" + strings.Repeat("a", 64)),
		ArchiveDigest: store.ArchiveDigest("sha256:" + strings.Repeat("b", 64)),
		Description:   description,
		License:       "MIT",
	}
	if err := s.PutResourceRevision(ctx, rev); err != nil {
		t.Fatalf("PutResourceRevision: %v", err)
	}
	manifest := store.RevisionDigest("sha256:" + strings.Repeat("c", 64))
	if err := s.PutRegistryOccurrence(ctx, store.RegistryOccurrence{
		RegistryID: rev.Coordinate.Registry, Ref: "main", Commit: "commit", RegistryRevisionManifestDigest: manifest,
		Acquisition: store.AcquisitionMirror,
	}); err != nil {
		t.Fatalf("PutRegistryOccurrence: %v", err)
	}
	if err := s.PutResourceOccurrence(ctx, store.ResourceOccurrence{
		Coordinate: rev.Coordinate, ContentDigest: rev.ContentDigest, Commit: "commit", ManifestDigest: manifest,
	}); err != nil {
		t.Fatalf("PutResourceOccurrence: %v", err)
	}
	assessment := store.ResourceAssessment{
		Coordinate: rev.Coordinate, ContentDigest: rev.ContentDigest, AnalyzerVersion: "analyzer/v1",
		PolicyDigest: store.PolicyDigest("sha256:" + strings.Repeat("d", 64)), Decision: store.AssessmentDecisionAllow,
		InspectionManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("e", 64)), AssessedAt: time.Now().UTC(),
	}
	if err := s.PutResourceAssessment(ctx, assessment); err != nil {
		t.Fatalf("PutResourceAssessment: %v", err)
	}
	if err := s.SetCurrentResourceAssessment(ctx, assessment); err != nil {
		t.Fatalf("SetCurrentResourceAssessment: %v", err)
	}
	return rev
}

func openSeededStore(t *testing.T) *sqlite.Store {
	t.Helper()
	ctx := context.Background()
	s := sqlite.New(filepath.Join(t.TempDir(), "marketplace.db"))
	if err := s.Open(ctx); err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.PutMarketplace(ctx, store.Marketplace{ID: "mp", Name: "Marketplace"}); err != nil {
		t.Fatalf("PutMarketplace: %v", err)
	}
	if err := s.PutRegistry(ctx, store.Registry{ID: "reg", Slug: "reg", Listed: true, Acquisition: store.AcquisitionMirror}); err != nil {
		t.Fatalf("PutRegistry: %v", err)
	}
	return s
}
