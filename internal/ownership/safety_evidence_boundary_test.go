package ownership

import (
	"errors"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"os"
	"path/filepath"
	"testing"
)

// spec: owned-entry-reconciliation/aliased-safety-manifest-cannot-nominate-orphan-removal
func TestOrphanCandidatesRefuseAliasedSafetyManifest(t *testing.T) {
	f := newFixture(t)
	f.writeAggregate(priorContent)
	store := f.store()
	entry := mcpEntry("generated", "generated-server", `{"command":"new"}`)
	result := mustApply(t, store, Mutation{Rel: f.rel, AbsFile: f.absFile, NextBytes: []byte(nextContent), Entries: []Entry{entry}, Reason: ReasonSync})
	if err := os.Remove(store.StateFile()); err != nil {
		t.Fatal(err)
	}
	proof, err := store.Proof(f.rel)
	if !errors.Is(err, ErrStateMissing) || proof.OwnedCount() != 0 {
		t.Fatalf("orphan fixture did not lose ownership proof: %v", err)
	}
	manifestPath := metaPathFor(result.BackupPath)
	foreign := filepath.Join(t.TempDir(), "foreign-manifest")
	if err := os.Rename(manifestPath, foreign); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(foreign)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreign, manifestPath); err != nil {
		t.Fatal(err)
	}
	existing := []EntryValue{{ID: entry.ID(), ValueDigest: entry.ValueDigest}}
	candidates, err := store.OrphanCandidates(proof, f.rel, existing, nil)
	if len(candidates) != 0 || (!errors.Is(err, fsboundary.ErrUnsafePath) && !errors.Is(err, fsboundary.ErrUnsafeFile)) {
		t.Fatalf("foreign safety claims nominated orphan removal: %v %v", candidates, err)
	}
	if data, err := os.ReadFile(foreign); err != nil || string(data) != string(before) {
		t.Fatalf("foreign safety metadata changed: %v", err)
	}
	if got, _ := f.readAggregate(); got != nextContent {
		t.Fatalf("evidence read changed aggregate: %q", got)
	}
	if err := os.Remove(manifestPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(foreign, manifestPath); err != nil {
		t.Fatal(err)
	}
	candidates, err = store.OrphanCandidates(proof, f.rel, existing, nil)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("valid real safety evidence failed orphan nomination: %v %v", candidates, err)
	}
}
