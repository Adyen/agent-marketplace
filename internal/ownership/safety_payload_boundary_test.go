package ownership

import (
	"errors"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"os"
	"path/filepath"
	"testing"
)

// spec: owned-entry-reconciliation/retained-safety-payload-alias-refuses-before-reading
func TestRetainedSafetyPayloadRefusesAliasedGeneration(t *testing.T) {
	f := newFixture(t)
	f.writeAggregate(priorContent)
	store := f.store()
	result := mustApply(t, store, Mutation{Rel: f.rel, AbsFile: f.absFile, NextBytes: []byte(nextContent), Reason: ReasonSync})
	backups, err := store.SafetyBackups(f.rel)
	if err != nil || len(backups) != 1 {
		t.Fatalf("real retained payload was not listed: %v %v", backups, err)
	}
	retained := filepath.Join(t.TempDir(), "retained-attempt-payload")
	if err := os.Rename(result.BackupPath, retained); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(t.TempDir(), "inert-foreign-payload")
	if err := os.WriteFile(foreign, []byte("inert foreign payload bytes"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreign, result.BackupPath); err != nil {
		t.Fatal(err)
	}
	data, err := backups[0].RawBytes()
	if len(data) != 0 || (!errors.Is(err, fsboundary.ErrUnsafePath) && !errors.Is(err, fsboundary.ErrUnsafeFile) && !errors.Is(err, fsboundary.ErrGenerationConflict)) {
		t.Fatalf("retained reader imported aliased foreign bytes: %q %v", data, err)
	}
	if data, err := os.ReadFile(foreign); err != nil || string(data) != "inert foreign payload bytes" {
		t.Fatalf("foreign payload changed: %q %v", data, err)
	}
	if data, err := os.ReadFile(retained); err != nil || string(data) != priorContent {
		t.Fatalf("original payload changed: %q %v", data, err)
	}
	if err := os.Remove(result.BackupPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(retained, result.BackupPath); err != nil {
		t.Fatal(err)
	}
	backups, err = store.SafetyBackups(f.rel)
	if err != nil || len(backups) != 1 {
		t.Fatalf("restored real payload not listed: %v %v", backups, err)
	}
	data, err = backups[0].RawBytes()
	if err != nil || string(data) != priorContent {
		t.Fatalf("valid actual raw backup bytes lost: %q %v", data, err)
	}
}
