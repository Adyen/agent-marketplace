package windowstest

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Adyen/agent-marketplace/internal/backup"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/target"
)

func sandbox(t *testing.T) (string, string) {
	t.Helper()
	t.Setenv("USERPROFILE", t.TempDir())
	path, err := backup.Dir()
	if err != nil {
		t.Fatal(err)
	}
	return t.TempDir(), filepath.Join(path, string(target.TargetFactory))
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Use a fixed timestamp distinct from archive creation time.
const nestedMtimeUnix = 946684800

func putNestedSource(t *testing.T, path string) {
	t.Helper()
	put(t, path, "nested source bytes")
	mtime := time.Unix(nestedMtimeUnix, 0)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func create(root string) error {
	return backup.Create(map[target.Target]backup.ManagedPaths{target.TargetFactory: {Root: root, RelPaths: []string{"skills"}}})
}

// spec: backup-recovery/windows-ordinary-backups-archive-nested-files-and-rotate
func TestWindowsOrdinaryBackupCreateListRotate(t *testing.T) {
	root, dir := sandbox(t)
	putNestedSource(t, filepath.Join(root, "skills", "nested", "entry.txt"))
	if err := create(root); err != nil {
		t.Fatal(err)
	}
	listed, err := backup.ListBackups()
	if err != nil || len(listed[target.TargetFactory]) != 1 {
		t.Fatalf("list created archive: %v, %v", listed, err)
	}
	archive := filepath.Join(dir, listed[target.TargetFactory][0]+".tar.gz")
	assertNestedArchive(t, archive)
	// Give two copies of the genuine archive fixed timestamps so retention
	// does not depend on the clock or the archive sequence allocator.
	const older, newest = "2000-01-01-010000", "2000-01-01-020000"
	olderPath := filepath.Join(dir, older+".tar.gz")
	if err := os.Rename(archive, olderPath); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(olderPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, newest+".tar.gz"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	listed, err = backup.ListBackups()
	if err != nil || !slices.Equal(listed[target.TargetFactory], []string{older, newest}) {
		t.Fatalf("list two archives: %v, %v", listed, err)
	}
	if err := backup.Rotate(backup.Config{MaxDays: 1, MaxPerDay: 1}); err != nil {
		t.Fatal(err)
	}
	listed, err = backup.ListBackups()
	if err != nil || !slices.Equal(listed[target.TargetFactory], []string{newest}) {
		t.Fatalf("list retained archive: %v, %v", listed, err)
	}
	assertNestedArchive(t, filepath.Join(dir, newest+".tar.gz"))
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("retention directory: %v, %v", entries, err)
	}
}

func assertNestedArchive(t *testing.T, path string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			t.Fatal("nested file missing from archive")
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == "skills/nested/entry.txt" {
			if h.Typeflag != tar.TypeReg || h.Size != int64(len("nested source bytes")) || h.ModTime.Unix() != nestedMtimeUnix {
				t.Fatalf("nested file metadata: type=%d size=%d mtime=%v", h.Typeflag, h.Size, h.ModTime)
			}
			b, err := io.ReadAll(tr)
			if err != nil || string(b) != "nested source bytes" {
				t.Fatalf("nested file bytes: %q, %v", b, err)
			}
			return
		}
	}
}

// spec: backup-recovery/windows-failed-archive-cleanup-preserves-another-hard-link
func TestWindowsFailedBackupCleansUpItsHardLinkedArchive(t *testing.T) {
	root, dir := sandbox(t)
	nested := filepath.Join(root, "skills", "nested")
	putNestedSource(t, filepath.Join(nested, "entry.txt"))
	retained := filepath.Join(t.TempDir(), "retained-source")
	alias := filepath.Join(t.TempDir(), "retained-archive.tar.gz")
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	var archive string
	var linkedID fsboundary.Identity
	slog.SetDefault(slog.New(phaseObserver{
		Handler: slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}),
		phase:   "backup-source-directory-descend",
		swap: func() {
			if archive != "" {
				return
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 || entries[0].IsDir() {
				t.Fatalf("expected one in-progress archive: %v, %v", entries, err)
			}
			archive = filepath.Join(dir, entries[0].Name())
			if err := os.Link(archive, alias); err != nil {
				t.Fatal(err)
			}
			linkedID, err = fsboundary.LstatIdentity(archive)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(nested, retained); err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(nested, "foreign.txt"), "foreign source bytes")
		},
	}))
	if err := create(root); archive == "" || !errors.Is(err, fsboundary.ErrGenerationConflict) {
		t.Fatalf("Create = %v, archive = %q; want generation conflict", err, archive)
	}
	if _, err := os.Lstat(archive); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("failed archive name remains: %v", err)
	}
	if id, err := fsboundary.LstatIdentity(alias); err != nil || !id.SameObject(linkedID) || linkedID.Links != 2 || id.Links != 1 {
		t.Fatalf("other hard-link name changed: before %+v, after %+v, error %v", linkedID, id, err)
	}
	listed, err := backup.ListBackups()
	if err != nil || len(listed[target.TargetFactory]) != 0 {
		t.Fatalf("failed archive is visible in listing: %v, %v", listed, err)
	}
	if got, err := os.ReadFile(filepath.Join(nested, "foreign.txt")); err != nil || string(got) != "foreign source bytes" {
		t.Fatalf("replacement source changed: %q, %v", got, err)
	}
}

type phaseObserver struct {
	slog.Handler
	phase string
	swap  func()
}

func (o phaseObserver) Handle(ctx context.Context, r slog.Record) error {
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "phase" && a.Value.String() == o.phase {
			o.swap()
			return false
		}
		return true
	})
	return o.Handler.Handle(ctx, r)
}

func observeSwap(t *testing.T, phase, original, retained, replacementName string) *bool {
	t.Helper()
	swapped := false
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	slog.SetDefault(slog.New(phaseObserver{Handler: slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}), phase: phase, swap: func() {
		if swapped {
			return
		}
		swapped = true
		if err := os.Rename(original, retained); err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(original, replacementName), "foreign bytes")
		if phase == "backup-retention-target" {
			put(t, filepath.Join(original, "2000-01-01-020000.tar.gz"), "newer foreign bytes")
		}
	}}))
	return &swapped
}

// spec: backup-recovery/windows-ordinary-backups-refuse-replaced-directories
func TestWindowsOrdinaryBackupRefusesReplacements(t *testing.T) {
	for _, phase := range []string{"backup-source-directory-descend", "backup-listing-target", "backup-retention-target"} {
		t.Run(phase, func(t *testing.T) {
			root, dir := sandbox(t)
			original := filepath.Join(root, "skills", "nested")
			putNestedSource(t, filepath.Join(original, "entry.txt"))
			run := func() error { return create(root) }
			replacement := "foreign.txt"
			if phase != "backup-source-directory-descend" {
				if err := create(root); err != nil {
					t.Fatal(err)
				}
				original = dir
				replacement = "2000-01-01-010000.tar.gz"
				run = func() error { return backup.Rotate(backup.Config{MaxDays: 1, MaxPerDay: 1}) }
				if phase == "backup-listing-target" {
					run = func() error {
						list, err := backup.ListBackups()
						if len(list) != 0 {
							t.Errorf("listed replaced target: %v", list)
						}
						return err
					}
				}
			}
			retained := filepath.Join(t.TempDir(), "retained")
			swapped := observeSwap(t, phase, original, retained, replacement)
			if err := run(); !*swapped || !errors.Is(err, fsboundary.ErrGenerationConflict) {
				t.Fatalf("swap=%v, error=%v", *swapped, err)
			}
			if b, err := os.ReadFile(filepath.Join(original, replacement)); err != nil || string(b) != "foreign bytes" {
				t.Fatalf("foreign output: %q, %v", b, err)
			}
			if phase == "backup-retention-target" {
				if b, err := os.ReadFile(filepath.Join(original, "2000-01-01-020000.tar.gz")); err != nil || string(b) != "newer foreign bytes" {
					t.Fatalf("newer foreign archive: %q, %v", b, err)
				}
			}
			if phase == "backup-source-directory-descend" {
				if b, err := os.ReadFile(filepath.Join(retained, "entry.txt")); err != nil || string(b) != "nested source bytes" {
					t.Fatalf("original source: %q, %v", b, err)
				}
				if entries, err := os.ReadDir(dir); !errors.Is(err, fs.ErrNotExist) && (err != nil || len(entries) != 0) {
					t.Fatalf("archive residue: %v, %v", entries, err)
				}
			} else {
				entries, err := os.ReadDir(retained)
				if err != nil || len(entries) != 1 {
					t.Fatalf("original archives: %v, %v", entries, err)
				}
				assertNestedArchive(t, filepath.Join(retained, entries[0].Name()))
			}
		})
	}
}
