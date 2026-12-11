package postgres_test

import (
	"context"
	"errors"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/postgres"
	"testing"
	"time"
)

const testRequiresJSON = `[{"kind":"skill","name":"helper"},{"kind":"command","name":"lint","registry":"other","path":"shared"}]`

func seedRequiresStore(t *testing.T) *postgres.Store {
	t.Helper()
	ctx := context.Background()
	s, _ := newTestStore(t)
	if err := s.PutMarketplace(ctx, store.Marketplace{ID: "mp", Name: "Marketplace"}); err != nil {
		t.Fatalf("PutMarketplace: %v", err)
	}
	if err := s.PutRegistry(ctx, store.Registry{ID: "reg", Slug: "reg", Listed: true, Acquisition: store.AcquisitionMirror}); err != nil {
		t.Fatalf("PutRegistry: %v", err)
	}
	return s
}

// putCurrentRevision seeds a resource revision with its registry occurrence,
// resource occurrence, and a current assessment so it is head-visible.
func putCurrentRevision(t *testing.T, s *postgres.Store, kind, name, commit, manifest string, roots []store.RegistryRoot, sourcePath, requires string) store.ResourceRevision {
	t.Helper()
	ctx := context.Background()
	coord := store.ResourceCoordinate{Marketplace: "mp", Registry: "reg", Kind: kind, Name: name}
	rev := store.ResourceRevision{
		Coordinate:    coord,
		ContentDigest: store.RevisionDigest(digestOf("a")),
		Requires:      requires,
	}
	if err := s.PutResourceRevision(ctx, rev); err != nil {
		t.Fatalf("PutResourceRevision: %v", err)
	}
	if err := s.PutRegistryOccurrence(ctx, store.RegistryOccurrence{
		RegistryID: coord.Registry, Ref: "main", Commit: commit, Roots: roots,
		RegistryRevisionManifestDigest: store.RevisionDigest(manifest),
		Acquisition:                    store.AcquisitionMirror,
	}); err != nil {
		t.Fatalf("PutRegistryOccurrence: %v", err)
	}
	if err := s.PutResourceOccurrence(ctx, store.ResourceOccurrence{
		Coordinate: coord, ContentDigest: rev.ContentDigest, Commit: commit,
		ManifestDigest: store.RevisionDigest(manifest), SourcePath: sourcePath,
	}); err != nil {
		t.Fatalf("PutResourceOccurrence: %v", err)
	}
	assessment, err := store.FinalizeResourceAssessment(store.ResourceAssessment{
		Coordinate: coord, ContentDigest: rev.ContentDigest, AnalyzerVersion: "analyzer/v1",
		PolicyDigest: store.PolicyDigest(digestOf("d")), Decision: store.AssessmentDecisionAllow,
		InspectionManifestDigest: store.RevisionDigest(digestOf("e")), AssessedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("FinalizeResourceAssessment: %v", err)
	}
	if err := s.PutResourceAssessment(ctx, assessment); err != nil {
		t.Fatalf("PutResourceAssessment: %v", err)
	}
	if err := s.SetCurrentResourceAssessment(ctx, assessment); err != nil {
		t.Fatalf("SetCurrentResourceAssessment: %v", err)
	}
	return rev
}

// spec: marketplace-publication/declared-prerequisites-are-indexed-in-declaration-order
// spec: marketplace-publication/revision-published-before-indexing-stays-unindexed
// spec: marketplace-publication/conflicting-prerequisites-for-an-indexed-revision-are-rejected
func TestRequiresStoredRepairedAndConflicting(t *testing.T) {
	ctx := context.Background()
	s := seedRequiresStore(t)
	rev := putCurrentRevision(t, s, "skill", "review", "commit", digestOf("c"), nil, "", "")

	got, err := s.GetResourceRevision(ctx, rev.Coordinate, rev.ContentDigest)
	if err != nil {
		t.Fatal(err)
	}
	if got.Requires != "" {
		t.Fatalf("requires before indexing = %q, want unindexed", got.Requires)
	}

	// A later publication of the same content records its prerequisites.
	indexed := rev
	indexed.Requires = testRequiresJSON
	if err := s.PutResourceRevision(ctx, indexed); err != nil {
		t.Fatalf("re-publish fills unindexed requires: %v", err)
	}
	got, err = s.GetResourceRevision(ctx, rev.Coordinate, rev.ContentDigest)
	if err != nil {
		t.Fatal(err)
	}
	if got.Requires != testRequiresJSON {
		t.Fatalf("requires = %q, want %q", got.Requires, testRequiresJSON)
	}

	// Re-publication of the same indexed value is idempotent.
	if err := s.PutResourceRevision(ctx, indexed); err != nil {
		t.Fatalf("idempotent re-publish: %v", err)
	}

	// A different indexed value conflicts as immutable metadata.
	conflicting := rev
	conflicting.Requires = `[{"kind":"skill","name":"other"}]`
	err = s.PutResourceRevision(ctx, conflicting)
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("conflicting requires error = %v, want ErrConflict", err)
	}
	got, err = s.GetResourceRevision(ctx, rev.Coordinate, rev.ContentDigest)
	if err != nil {
		t.Fatal(err)
	}
	if got.Requires != testRequiresJSON {
		t.Fatalf("requires after conflict = %q, want %q", got.Requires, testRequiresJSON)
	}
}

// spec: marketplace-api/path-hint-must-equal-the-derived-source-root
// spec: marketplace-api/file-prefix-or-ambiguous-root-does-not-satisfy-a-path-hint
func TestGetCurrentOccurrenceRoots(t *testing.T) {
	ctx := context.Background()
	s := seedRequiresStore(t)
	coord := store.ResourceCoordinate{Marketplace: "mp", Registry: "reg", Kind: "skill", Name: "rooted"}
	rev := store.ResourceRevision{Coordinate: coord, ContentDigest: store.RevisionDigest(digestOf("9"))}
	if err := s.PutResourceRevision(ctx, rev); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRegistryOccurrence(ctx, store.RegistryOccurrence{
		RegistryID: "reg", Ref: "main", Commit: "c3", Roots: []store.RegistryRoot{{Path: "teams"}, {Path: "shared"}},
		RegistryRevisionManifestDigest: store.RevisionDigest(digestOf("8")), Acquisition: store.AcquisitionMirror,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRegistryHead(ctx, "reg", "c3", "commit"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutResourceOccurrence(ctx, store.ResourceOccurrence{
		Coordinate: coord, ContentDigest: rev.ContentDigest, Commit: "c3", ManifestDigest: store.RevisionDigest(digestOf("8")),
		SourcePath: "teams/review/SKILL.md",
	}); err != nil {
		t.Fatal(err)
	}

	roots, err := s.GetCurrentOccurrenceRoots(ctx, coord)
	if err != nil {
		t.Fatal(err)
	}
	if roots.ContentDigest != rev.ContentDigest || roots.SourcePath != "teams/review/SKILL.md" || len(roots.Roots) != 2 {
		t.Fatalf("roots = %+v", roots)
	}
	if !store.SourceRootMatches(roots.Roots, roots.SourcePath, "teams") {
		t.Fatal("path hint equal to the derived source root must match")
	}
	if store.SourceRootMatches(roots.Roots, roots.SourcePath, "teams/review") {
		t.Fatal("file prefix that is not the derived source root must not match")
	}

	if _, ok := store.DerivedSourceRoot([]store.RegistryRoot{{Path: ""}, {Path: "teams"}}, "teams/review/SKILL.md"); ok {
		t.Fatal("nested roots make the derived source root ambiguous")
	}

	missing := coord
	missing.Name = "absent"
	if _, err := s.GetCurrentOccurrenceRoots(ctx, missing); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing occurrence error = %v, want ErrNotFound", err)
	}
}
