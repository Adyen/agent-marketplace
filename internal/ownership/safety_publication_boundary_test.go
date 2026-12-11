package ownership

import (
	"errors"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// spec: owned-entry-reconciliation/safety-publication-refuses-retargeted-directory
func TestBackupOnlyRefusesRetargetedSafetyDirectory(t *testing.T) {
	f := newFixture(t)
	f.writeAggregate(priorContent)
	foreign := t.TempDir()
	retained := filepath.Join(t.TempDir(), "retained-safety-directory")
	var directory string
	changed := false
	store := f.store(WithClock(func() time.Time {
		if _, err := os.Lstat(directory); !changed && err == nil {
			changed = true
			if err := os.Rename(directory, retained); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(foreign, directory); err != nil {
				t.Fatal(err)
			}
		}
		return time.Date(2026, 10, 4, 1, 0, 0, 0, time.UTC)
	}))
	directory = store.SafetyBackupDir(f.rel)
	path, err := store.BackupOnly(f.rel, f.absFile, ReasonSync)
	if path != "" || (!errors.Is(err, fsboundary.ErrUnsafePath) && !errors.Is(err, fsboundary.ErrGenerationConflict)) {
		t.Fatalf("retargeted safety publication admitted: %s %v", path, err)
	}
	if entries, err := os.ReadDir(foreign); err != nil || len(entries) != 0 {
		t.Fatalf("safety bytes escaped to foreign directory: %v %v", entries, err)
	}
	if entries, err := os.ReadDir(retained); err != nil || len(entries) != 0 {
		t.Fatalf("refused safety attempt left payload/staging residue: %v %v", entries, err)
	}
	if got, _ := f.readAggregate(); got != priorContent {
		t.Fatalf("backup refusal changed aggregate: %q", got)
	}
	if err := os.Remove(directory); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(retained, directory); err != nil {
		t.Fatal(err)
	}
	path, err = store.BackupOnly(f.rel, f.absFile, ReasonSync)
	if err != nil || path == "" {
		t.Fatalf("healthy backup-only publication failed: %s %v", path, err)
	}
	for _, private := range []string{store.recordDir(), directory, path, metaPathFor(path)} {
		info, err := os.Stat(private)
		if err != nil {
			t.Fatal(err)
		}
		want := os.FileMode(0o600)
		if info.IsDir() {
			want = 0o700
		}
		if info.Mode().Perm() != want {
			t.Fatalf("private creation mode: %s %o want %o", private, info.Mode().Perm(), want)
		}
	}
	backups, err := store.SafetyBackups(f.rel)
	if err != nil || len(backups) != 1 {
		t.Fatalf("healthy published evidence not readable: %v %v", backups, err)
	}
	if data, err := backups[0].RawBytes(); err != nil || string(data) != priorContent {
		t.Fatalf("healthy safety backup lost actual prior bytes: %q %v", data, err)
	}
}
