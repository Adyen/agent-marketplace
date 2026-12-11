package sqlite_test

import (
	"context"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"testing"
)

const testRequiresJSON = `[{"kind":"skill","name":"helper"},{"kind":"command","name":"lint","registry":"other","path":"shared"}]`

// spec: marketplace-api/listed-other-registry-dependent-is-listed
// spec: marketplace-api/hidden-and-unlisted-dependents-are-not-listed
func TestListCurrentRequirementCandidatesScopesByListedRegistry(t *testing.T) {
	ctx := context.Background()
	s := openSeededStore(t)
	if err := s.PutRegistry(ctx, store.Registry{ID: "reg-unlisted", Slug: "hidden-reg", Listed: false, Acquisition: store.AcquisitionMirror}); err != nil {
		t.Fatal(err)
	}
	listed := seedRevision(t, s, "dep-listed", "")
	listed.Requires = testRequiresJSON
	if err := s.PutResourceRevision(ctx, listed); err != nil {
		t.Fatal(err)
	}
	// Same-registry hook and mcp revisions are out of scope for dependents.
	for _, tc := range []struct{ kind, name, requires string }{
		{"hook", "dep-hook", testRequiresJSON},
		{"mcpserver", "dep-mcp", testRequiresJSON},
	} {
		rev := store.ResourceRevision{
			Coordinate:    store.ResourceCoordinate{Marketplace: "mp", Registry: "reg", Kind: tc.kind, Name: tc.name},
			ContentDigest: store.RevisionDigest(store.RevisionDigest("sha256:5555555555555555555555555555555555555555555555555555555555555555")),
			Requires:      tc.requires,
		}
		if err := s.PutResourceRevision(ctx, rev); err != nil {
			t.Fatal(err)
		}
		if err := s.PutResourceOccurrence(ctx, store.ResourceOccurrence{
			Coordinate: rev.Coordinate, ContentDigest: rev.ContentDigest, Commit: "commit", ManifestDigest: "sha256:2222222222222222222222222222222222222222222222222222222222222222",
		}); err != nil {
			t.Fatal(err)
		}
	}
	// An unlisted other-registry dependent is not a candidate.
	other := store.ResourceRevision{
		Coordinate:    store.ResourceCoordinate{Marketplace: "mp", Registry: "reg-unlisted", Kind: "skill", Name: "dep-unlisted"},
		ContentDigest: store.RevisionDigest(store.RevisionDigest("sha256:6666666666666666666666666666666666666666666666666666666666666666")),
		Requires:      testRequiresJSON,
	}
	if err := s.PutResourceRevision(ctx, other); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRegistryOccurrence(ctx, store.RegistryOccurrence{
		RegistryID: "reg-unlisted", Ref: "main", Commit: "c2", RegistryRevisionManifestDigest: "sha256:7777777777777777777777777777777777777777777777777777777777777777",
		Acquisition: store.AcquisitionMirror,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutResourceOccurrence(ctx, store.ResourceOccurrence{
		Coordinate: other.Coordinate, ContentDigest: other.ContentDigest, Commit: "c2", ManifestDigest: "sha256:7777777777777777777777777777777777777777777777777777777777777777",
	}); err != nil {
		t.Fatal(err)
	}

	candidates, err := s.ListCurrentRequirementCandidates(ctx, "mp", "reg")
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]string)
	for _, c := range candidates {
		got[c.RegistrySlug+"/"+c.Kind+"/"+c.Name] = c.Requires
	}
	if len(candidates) == 0 || got["reg/skill/dep-listed"] != testRequiresJSON {
		t.Fatalf("candidates = %+v, want reg/skill/dep-listed with requires", candidates)
	}
	if _, ok := got["hidden-reg/skill/dep-unlisted"]; ok {
		t.Fatalf("unlisted other-registry dependent listed: %+v", candidates)
	}
	if _, ok := got["reg/hook/dep-hook"]; ok {
		t.Fatalf("hook dependent listed: %+v", candidates)
	}

	// From the unlisted registry's own perspective it is in scope.
	own, err := s.ListCurrentRequirementCandidates(ctx, "mp", "reg-unlisted")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range own {
		if c.RegistrySlug == "hidden-reg" && c.Name == "dep-unlisted" {
			found = true
		}
	}
	if !found {
		t.Fatalf("own-registry unlisted dependent missing: %+v", own)
	}
}
