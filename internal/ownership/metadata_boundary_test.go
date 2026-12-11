package ownership

import (
	"errors"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"os"
	"path/filepath"
	"testing"
)

// spec: owned-entry-reconciliation/aliased-journal-cannot-authorize-recovery
func TestRecoverRefusesAliasedJournal(t *testing.T) {
	f := newFixture(t)
	f.writeAggregate(priorContent)
	crashing := f.store(WithCrasher(CrashAt(CrashAfterJournalPrepared)))
	_, err := crashing.Apply(Mutation{Rel: f.rel, AbsFile: f.absFile, NextBytes: []byte(nextContent), Reason: ReasonSync, ExpectPriorDigest: Digest([]byte(priorContent))})
	if !errors.Is(err, ErrInjectedCrash) {
		t.Fatalf("journal fixture did not reach prepared crash: %v", err)
	}
	store := f.store()
	foreign := filepath.Join(t.TempDir(), "foreign-journal")
	if err := os.Rename(store.JournalFile(), foreign); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(foreign)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreign, store.JournalFile()); err != nil {
		t.Fatal(err)
	}
	outcomes, err := store.Recover()
	if (!errors.Is(err, fsboundary.ErrUnsafePath) && !errors.Is(err, fsboundary.ErrUnsafeFile)) || len(outcomes) != 0 {
		t.Fatalf("foreign journal authorized recovery: %v %v", outcomes, err)
	}
	if link, err := os.Readlink(store.JournalFile()); err != nil || link != foreign {
		t.Fatalf("recovery changed journal alias: %q %v", link, err)
	}
	if got, err := os.ReadFile(foreign); err != nil || string(got) != string(before) {
		t.Fatalf("foreign journal changed: %v", err)
	}
	if got, _ := f.readAggregate(); got != priorContent {
		t.Fatalf("unsafe recovery changed aggregate: %q", got)
	}
	if err := os.Remove(store.JournalFile()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(foreign, store.JournalFile()); err != nil {
		t.Fatal(err)
	}
	outcomes, err = store.Recover()
	if err != nil || len(outcomes) != 1 || outcomes[0].Action != ActionRolledBack {
		t.Fatalf("valid prepared journal failed actual recovery: %v %v", outcomes, err)
	}
}

// spec: owned-entry-reconciliation/aliased-ownership-state-cannot-grant-proof
func TestProofRefusesAliasedOwnershipState(t *testing.T) {
	f := newFixture(t)
	f.writeAggregate(priorContent)
	store := f.store()
	entry := mcpEntry("generated", "generated-server", `{"command":"new"}`)
	mustApply(t, store, Mutation{Rel: f.rel, AbsFile: f.absFile, NextBytes: []byte(nextContent), Entries: []Entry{entry}, Reason: ReasonSync})
	foreign := filepath.Join(t.TempDir(), "foreign-state")
	if err := os.Rename(store.StateFile(), foreign); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(foreign)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreign, store.StateFile()); err != nil {
		t.Fatal(err)
	}
	proof, err := store.Proof(f.rel)
	if !errors.Is(err, ErrStateCorrupt) || (!errors.Is(err, fsboundary.ErrUnsafePath) && !errors.Is(err, fsboundary.ErrUnsafeFile)) {
		t.Fatalf("foreign state granted ownership proof: %v", err)
	}
	coded, ok := diag.AsCodedError(err)
	if !ok || coded.Code != diag.CodeOwnershipStateCorrupt {
		t.Fatalf("state refusal diagnostic: %v", err)
	}
	if proof.OwnedCount() != 0 || proof.Classify(entry.ID(), entry.ValueDigest) != StatusUnmanaged {
		t.Fatal("aliased state authorized an owned entry")
	}
	if got, err := os.ReadFile(foreign); err != nil || string(got) != string(before) {
		t.Fatalf("foreign state changed: %v", err)
	}
	if got, _ := f.readAggregate(); got != nextContent {
		t.Fatalf("proof read changed aggregate: %q", got)
	}
	if err := os.Remove(store.StateFile()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(foreign, store.StateFile()); err != nil {
		t.Fatal(err)
	}
	proof, err = store.Proof(f.rel)
	if err != nil || proof.OwnedCount() != 1 || proof.Classify(entry.ID(), entry.ValueDigest) != StatusOwnedClean {
		t.Fatalf("valid real state lost ownership proof: %v", err)
	}
}
