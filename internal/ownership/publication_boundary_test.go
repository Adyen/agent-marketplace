package ownership

import (
	"os"
	"path/filepath"
	"testing"
)

type publicationBoundaryCrasher func(CrashPoint) error

func (c publicationBoundaryCrasher) Crash(point CrashPoint) error { return c(point) }

// spec: owned-entry-reconciliation/durable-staging-refusal-preserves-authority
func TestApplyRetargetedParentDoesNotStageOutsideRoot(t *testing.T) {
	f := newFixture(t)
	f.writeAggregate("{\"prior\":true}\n")
	foreign := f.t.TempDir()
	foreignFile := filepath.Join(foreign, filepath.Base(f.absFile))
	if err := os.WriteFile(foreignFile, []byte("{\"foreign\":true}\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	retained := filepath.Join(filepath.Dir(f.targetRoot), "retained-root")
	hit := false
	stagedOutside := false
	store := f.store(WithCrasher(publicationBoundaryCrasher(func(point CrashPoint) error {
		if point == CrashAfterStagedWrite {
			entries, err := os.ReadDir(foreign)
			if err != nil {
				t.Fatal(err)
			}
			stagedOutside = len(entries) != 1
			return nil
		}
		if point != CrashAfterJournalPrepared {
			return nil
		}
		hit = true
		if err := os.Rename(f.targetRoot, retained); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(foreign, f.targetRoot); err != nil {
			t.Fatal(err)
		}
		return nil
	})))
	_, err := store.Apply(Mutation{Rel: f.rel, AbsFile: f.absFile, NextBytes: []byte("{\"next\":true}\n"), Reason: ReasonSync, ExpectPriorDigest: Digest([]byte("{\"prior\":true}\n"))})
	if !hit || err == nil {
		t.Fatalf("staging parent retarget fixture did not refuse: hit=%v err=%v", hit, err)
	}
	if stagedOutside {
		t.Fatal("ownership staged private replacement bytes in the foreign namespace before refusal")
	}
	entries, err := os.ReadDir(foreign)
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(f.absFile) {
		t.Fatalf("ownership staging escaped into foreign root: %v %v", entries, err)
	}
	if data, err := os.ReadFile(foreignFile); err != nil || string(data) != "{\"foreign\":true}\n" {
		t.Fatalf("foreign bytes changed: %q %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(retained, filepath.Base(f.absFile))); err != nil || string(data) != "{\"prior\":true}\n" {
		t.Fatalf("admitted bytes changed: %q %v", data, err)
	}
	if entries, err := os.ReadDir(retained); err != nil || len(entries) != 1 {
		t.Fatalf("refused staging residue in admitted root: %v %v", entries, err)
	}
}
