package ownership

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Adyen/agent-marketplace/internal/backup"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
)

// Safety backups are MANDATORY: "Safety backups are mandatory even when
// configured backups are disabled."
//
// The mechanism is structural, not conditional: internal/backup's opt-out lives
// in backup.Config, which governs only the timestamped tar.gz archives that
// package writes under ~/.agent-marketplace/backups. The ownership store has no
// Config parameter and no Option that can switch backups off, so there is no
// code path in which a mutation is applied without one. This test proves it by
// running with the opt-out fully engaged.
func TestSafetyBackupIsMandatoryEvenWhenConfiguredBackupsAreDisabled(t *testing.T) {
	disabled := backup.Config{Enabled: false, MaxDays: 0, MaxPerDay: 0}
	if disabled.Enabled {
		t.Fatal("the test did not actually disable configured backups")
	}
	// Engage the opt-out exactly as the sync pipeline would, then assert it wrote
	// no archive and that the ownership store still backs the file up.
	if err := backup.Rotate(disabled); err != nil {
		t.Fatalf("backup.Rotate: %v", err)
	}
	archives, err := backup.ListBackups()
	if err != nil {
		t.Fatalf("backup.ListBackups: %v", err)
	}
	if len(archives) != 0 {
		t.Fatalf("configured backups produced %d archive sets while disabled", len(archives))
	}

	f := newFixture(t)
	f.writeAggregate(priorContent)
	st := f.store()
	res := mustApply(t, st, Mutation{Rel: f.rel, AbsFile: f.absFile, NextBytes: []byte(nextContent),
		Entries: []Entry{mcpEntry("generated", "generated-server", `{"command":"new"}`)}, Reason: ReasonSync})

	if res.BackupPath == "" {
		t.Fatal("Apply reported no safety backup path")
	}
	raw, err := os.ReadFile(res.BackupPath)
	if err != nil {
		t.Fatalf("read safety backup: %v", err)
	}
	// RAW BYTES: the exact original bytes, comments and all, not a
	// re-serialization.
	if string(raw) != priorContent {
		t.Fatalf("safety backup = %q, want the exact pre-mutation bytes %q", raw, priorContent)
	}
	if res.PriorDigest != Digest([]byte(priorContent)) {
		t.Fatalf("prior digest = %q, want the digest of the pre-mutation bytes", res.PriorDigest)
	}
	// It lives under the XDG state root, not under the repository or the cache.
	if !strings.HasPrefix(res.BackupPath, filepath.Join(st.StateRoot(), safetyDirName)) {
		t.Fatalf("safety backup %q is not under the XDG state safety-backups root", res.BackupPath)
	}
}

type retainedSafetyBackupSnapshot struct {
	path         string
	bytes        []byte
	info         os.FileInfo
	manifest     []byte
	manifestInfo os.FileInfo
}

func snapshotRetainedSafetyBackups(t *testing.T, st *Store, rel string) []retainedSafetyBackupSnapshot {
	t.Helper()
	backups, err := st.SafetyBackups(rel)
	if err != nil {
		t.Fatalf("SafetyBackups: %v", err)
	}
	snapshots := make([]retainedSafetyBackupSnapshot, 0, len(backups))
	for _, backup := range backups {
		data, info := fileSnapshot(t, backup.Path)
		manifest, manifestInfo := fileSnapshot(t, metaPathFor(backup.Path))
		snapshots = append(snapshots, retainedSafetyBackupSnapshot{
			path: backup.Path, bytes: data, info: info, manifest: manifest, manifestInfo: manifestInfo,
		})
	}
	return snapshots
}

func assertRetainedSafetyBackupsUnchanged(t *testing.T, st *Store, rel string, before []retainedSafetyBackupSnapshot) {
	t.Helper()
	after := snapshotRetainedSafetyBackups(t, st, rel)
	if len(after) != len(before) {
		t.Fatalf("retained backup count = %d, want unchanged count %d", len(after), len(before))
	}
	for i := range before {
		if after[i].path != before[i].path {
			t.Fatalf("retained backup[%d] path = %q, want unchanged %q", i, after[i].path, before[i].path)
		}
		assertOwnershipFileUnchanged(t, before[i].path, before[i].bytes, before[i].info)
		assertOwnershipFileUnchanged(t, metaPathFor(before[i].path), before[i].manifest, before[i].manifestInfo)
	}
}

func TestPlaceSafetyBackupPromotionRetryCompletesRetention(t *testing.T) {
	f := newFixture(t)
	st := f.store()
	for i := 0; i < SafetyBackupRetention; i++ {
		f.writeAggregate(string([]byte{byte('a' + i)}))
		if _, err := st.BackupOnly(f.rel, f.absFile, ReasonSync); err != nil {
			t.Fatalf("seed retained backup %d: %v", i, err)
		}
	}
	preimage := []byte("place preimage\n")
	f.writeAggregate(string(preimage))
	before := snapshotRetainedSafetyBackups(t, st, f.rel)
	if len(before) != SafetyBackupRetention {
		t.Fatalf("seeded backups = %d, want %d", len(before), SafetyBackupRetention)
	}
	backup := dependencytxn.PlaceSafetyBackup{
		StateRoot:    st.canonicalStateRoot,
		Root:         st.canonicalRoot,
		RootIdentity: st.rootIdentity,
		Path:         f.rel,
		ID:           strings.Repeat("a", 32),
		Expected:     dependencytxn.Generation{Exists: true, Digest: dependencytxn.Digest(preimage)},
	}
	if err := st.preparePlaceSafetyBackup(backup, preimage); err != nil {
		t.Fatalf("prepare tentative backup: %v", err)
	}
	tentative, err := st.safetyBackups(f.rel, safetyBackupSelection{placeID: backup.ID})
	if err != nil {
		t.Fatal(err)
	}
	var attempt *RetainedBackup
	for i := range tentative {
		if id, ok := placeSafetyBackupID(tentative[i].name); ok && id == backup.ID {
			attempt = &tentative[i]
			break
		}
	}
	if attempt == nil || attempt.Manifest.Reason != placeBackupPendingReason {
		t.Fatalf("prepared attempt = %#v, want pending place backup", attempt)
	}
	if err := st.publishPlaceSafetyBackup(backup); err != nil {
		t.Fatalf("validate published attempt: %v", err)
	}
	assertRetainedSafetyBackupsUnchanged(t, st, f.rel, before)
	if err := st.promotePlaceSafetyBackup(*attempt); err != nil {
		t.Fatalf("simulate crash after promotion: %v", err)
	}
	if err := st.retainPlaceSafetyBackup(backup); err != nil {
		t.Fatalf("replay retention callback: %v", err)
	}
	after := snapshotRetainedSafetyBackups(t, st, f.rel)
	if len(after) != SafetyBackupRetention || len(after) != len(before) {
		t.Fatalf("retained backups after promoted replay = %d, want %d", len(after), SafetyBackupRetention)
	}
	for i := range after[:len(after)-1] {
		if after[i].path != before[i+1].path || !bytes.Equal(after[i].bytes, before[i+1].bytes) ||
			!bytes.Equal(after[i].manifest, before[i+1].manifest) {
			t.Fatalf("retained backup[%d] = %#v, want prior backup[%d] unchanged", i, after[i], i+1)
		}
	}
	if !bytes.Equal(after[len(after)-1].bytes, preimage) {
		t.Fatalf("latest backup bytes = %q, want preimage %q", after[len(after)-1].bytes, preimage)
	}
	backups, err := st.SafetyBackups(f.rel)
	if err != nil || len(backups) != SafetyBackupRetention ||
		backups[len(backups)-1].Manifest.Reason != ReasonSync {
		t.Fatalf("retained place backups = %#v, %v; want promoted attempt among newest five", backups, err)
	}
}

func TestPlaceSafetyBackupRefusesRootReplacement(t *testing.T) {
	f := newFixture(t)
	raw := []byte("place preimage\n")
	f.writeAggregate(string(raw))
	st := f.store()
	backup := dependencytxn.PlaceSafetyBackup{
		StateRoot:    st.canonicalStateRoot,
		Root:         st.canonicalRoot,
		RootIdentity: st.rootIdentity,
		Path:         f.rel,
		ID:           strings.Repeat("b", 32),
		Expected:     dependencytxn.Generation{Exists: true, Digest: dependencytxn.Digest(raw)},
	}
	movedRoot := f.targetRoot + ".moved"
	if err := os.Rename(f.targetRoot, movedRoot); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.targetRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := st.preparePlaceSafetyBackup(backup, raw); !errors.Is(err, fsboundary.ErrGenerationConflict) {
		t.Fatalf("backup after root replacement = %v, want generation conflict", err)
	}
	backups, err := st.SafetyBackups(f.rel)
	if err != nil || len(backups) != 0 {
		t.Fatalf("root replacement created a safety backup: %#v, %v", backups, err)
	}
}

func TestPlaceSafetyBackupAcceptsAdjacentDotsAndRefusesTraversal(t *testing.T) {
	f := newFixture(t)
	f.rel = "config..json"
	f.absFile = filepath.Join(f.targetRoot, f.rel)
	raw := []byte("exact preimage\n")
	f.writeAggregate(string(raw))
	st := f.store()
	backup := dependencytxn.PlaceSafetyBackup{
		StateRoot: st.canonicalStateRoot, Root: st.canonicalRoot, RootIdentity: st.rootIdentity,
		Path: f.rel, ID: strings.Repeat("c", 32),
		Expected: dependencytxn.Generation{Exists: true, Digest: dependencytxn.Digest(raw)},
	}
	if err := st.preparePlaceSafetyBackup(backup, raw); err != nil {
		t.Fatalf("prepare backup for %q: %v", f.rel, err)
	}
	if err := st.publishPlaceSafetyBackup(backup); err != nil {
		t.Fatalf("validate backup for %q: %v", f.rel, err)
	}
	if err := st.retainPlaceSafetyBackup(backup); err != nil {
		t.Fatalf("retain backup for %q: %v", f.rel, err)
	}
	retained, err := st.SafetyBackups(f.rel)
	if err != nil || len(retained) != 1 {
		t.Fatalf("retained backup for %q = %#v, %v", f.rel, retained, err)
	}
	if got, err := retained[0].RawBytes(); err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("retained preimage for %q = %q, %v; want %q", f.rel, got, err, raw)
	}

	backup.Path = "../keys.json"
	backup.ID = strings.Repeat("d", 32)
	backup.Expected = dependencytxn.Generation{}
	if err := st.preparePlaceSafetyBackup(backup, nil); !errors.Is(err, fsboundary.ErrUnsafePath) {
		t.Fatalf("prepare traversal backup = %v, want unsafe-path refusal", err)
	}
}

func writePlaceSafetyTestMember(t *testing.T, st *Store, rel, id, random string, raw, manifest []byte) string {
	t.Helper()
	dir := st.SafetyBackupDir(rel)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Format("20060102T150405.000000000Z")
	path := filepath.Join(dir, stamp+"-place-"+id+"-"+random+backupSuffix)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if manifest != nil {
		if err := os.WriteFile(metaPathFor(path), manifest, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestPlaceSafetyScannerScopesAttemptsAndHistoricalFallback(t *testing.T) {
	f := newFixture(t)
	raw := []byte("known preimage\n")
	f.writeAggregate(string(raw))
	st := f.store()
	otherID := strings.Repeat("e", 32)
	other := writePlaceSafetyTestMember(t, st, f.rel, otherID, strings.Repeat("1", 32), []byte("unrelated"), []byte("{bad"))
	backup := dependencytxn.PlaceSafetyBackup{
		StateRoot: st.canonicalStateRoot, Root: st.canonicalRoot, RootIdentity: st.rootIdentity,
		Path: f.rel, ID: strings.Repeat("a", 32),
		Expected: dependencytxn.Generation{Exists: true, Digest: dependencytxn.Digest(raw)},
	}
	if err := st.preparePlaceSafetyBackup(backup, raw); err != nil {
		t.Fatalf("prepare with unrelated malformed manifest: %v", err)
	}
	if err := st.abandonPlaceSafetyBackup(backup); err != nil {
		t.Fatalf("abandon scoped attempt: %v", err)
	}
	if got, err := os.ReadFile(other); err != nil || string(got) != "unrelated" {
		t.Fatalf("unrelated backup after abandonment = %q, %v", got, err)
	}

	activeID := strings.Repeat("b", 32)
	activeCorrupt := writePlaceSafetyTestMember(t, st, f.rel, activeID, strings.Repeat("2", 32), raw, []byte("{bad"))
	active := backup
	active.ID = activeID
	if err := st.preparePlaceSafetyBackup(active, raw); err == nil {
		t.Fatal("prepare adopted an active attempt with a malformed manifest")
	}
	if got, err := os.ReadFile(activeCorrupt); err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("active malformed payload changed: %q, %v", got, err)
	}

	if _, err := st.BackupOnly(f.rel, f.absFile, ReasonSync); err != nil {
		t.Fatalf("create historical backup: %v", err)
	}
	historical, err := st.matchingRetainedPlacePreimage(dependencytxn.PlaceSafetyBackup{
		StateRoot: st.canonicalStateRoot, Root: st.canonicalRoot, RootIdentity: st.rootIdentity,
		Path: f.rel, ID: strings.Repeat("c", 32),
		Expected: dependencytxn.Generation{Exists: true, Digest: dependencytxn.Digest(raw)},
	})
	if err != nil || historical == nil {
		t.Fatalf("historical fallback with unrelated malformed manifests = %#v, %v", historical, err)
	}
	if got, err := historical.RawBytes(); err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("historical preimage = %q, %v; want %q", got, err, raw)
	}
}

func TestPlaceSafetyAbandonRemovesOnlyProvenUnmanifestedPayload(t *testing.T) {
	f := newFixture(t)
	raw := []byte("known preimage\n")
	f.writeAggregate(string(raw))
	st := f.store()
	backup := dependencytxn.PlaceSafetyBackup{
		StateRoot: st.canonicalStateRoot, Root: st.canonicalRoot, RootIdentity: st.rootIdentity,
		Path: f.rel, ID: strings.Repeat("a", 32),
		Expected: dependencytxn.Generation{Exists: true, Digest: dependencytxn.Digest(raw)},
	}
	if err := st.preparePlaceSafetyBackup(backup, raw); err != nil {
		t.Fatal(err)
	}
	complete, err := st.matchingPlaceSafetyBackupByExpected(backup)
	if err != nil || complete == nil {
		t.Fatalf("prepared complete snapshot = %#v, %v", complete, err)
	}
	if err := st.promotePlaceSafetyBackup(*complete); err != nil {
		t.Fatal(err)
	}
	matchingOrphan := writePlaceSafetyTestMember(t, st, f.rel, backup.ID, strings.Repeat("3", 32), raw, nil)
	mismatchingOrphan := writePlaceSafetyTestMember(t, st, f.rel, backup.ID, strings.Repeat("4", 32), []byte("unknown"), nil)
	otherID := strings.Repeat("e", 32)
	otherOrphan := writePlaceSafetyTestMember(t, st, f.rel, otherID, strings.Repeat("5", 32), raw, nil)
	if err := st.abandonPlaceSafetyBackup(backup); err != nil {
		t.Fatalf("abandon with unmanifested payloads: %v", err)
	}
	if _, err := os.Stat(matchingOrphan); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("proved orphan remains: %v", err)
	}
	for _, path := range []string{mismatchingOrphan, otherOrphan, complete.Path, metaPathFor(complete.Path)} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("unproved or promoted backup %s changed: %v", path, err)
		}
	}
}

func preparedHookEntry() Entry {
	entry := hookEntry("PreToolUse", "guard", `{"hooks":[{"type":"command","command":"echo safe"}]}`)
	entry.SourceDigest = "sha256:" + strings.Repeat("a", 64)
	return entry
}

func TestBackupPreparedMutationRecordsNextOwnedEntriesWithoutPublishing(t *testing.T) {
	f := newFixture(t)
	f.writeAggregate(priorContent)
	st := f.store()
	aggregateBefore, aggregateInfo := fileSnapshot(t, f.absFile)
	entry := preparedHookEntry()
	mutation := Mutation{
		Rel: f.rel, AbsFile: f.absFile, NextBytes: []byte(nextContent), Entries: []Entry{entry}, Reason: ReasonSync,
		ExpectPriorGeneration: 0, ExpectPriorDigest: Digest(aggregateBefore),
	}

	backupPath, err := st.BackupPreparedMutation(mutation)
	if err != nil {
		t.Fatalf("BackupPreparedMutation: %v", err)
	}
	backups, err := st.SafetyBackups(f.rel)
	if err != nil || len(backups) != 1 {
		t.Fatalf("SafetyBackups = %d / %v, want one backup", len(backups), err)
	}
	backup := backups[0]
	if backup.Path != backupPath {
		t.Fatalf("backup path = %q, want %q", backup.Path, backupPath)
	}
	raw, err := backup.RawBytes()
	if err != nil || string(raw) != priorContent {
		t.Fatalf("prepared backup bytes = %q / %v, want exact prior bytes", raw, err)
	}
	if backup.Manifest.Generation != 1 || backup.Manifest.PriorDigest != Digest(aggregateBefore) ||
		backup.Manifest.PriorAbsent || !reflect.DeepEqual(backup.Manifest.ManagedEntries, []Entry{entry}) {
		t.Fatalf("prepared backup manifest = %+v", backup.Manifest)
	}
	backupInfo, err := os.Stat(backup.Path)
	if err != nil || backupInfo.Mode().Perm() != 0o600 {
		t.Fatalf("prepared backup mode = %v / %v, want 0600", backupInfo, err)
	}
	manifestInfo, err := os.Stat(metaPathFor(backup.Path))
	if err != nil || manifestInfo.Mode().Perm() != 0o600 {
		t.Fatalf("prepared backup manifest mode = %v / %v, want 0600", manifestInfo, err)
	}
	assertOwnershipFileUnchanged(t, f.absFile, aggregateBefore, aggregateInfo)
	if fileExists(t, st.StateFile()) || fileExists(t, st.JournalFile()) {
		t.Fatal("BackupPreparedMutation published ownership state or a journal")
	}
}

func TestBackupOnlyDoesNotRecordManagedEntries(t *testing.T) {
	f := newFixture(t)
	f.writeAggregate(priorContent)
	st := f.store()
	if _, err := st.BackupOnly(f.rel, f.absFile, ReasonSync); err != nil {
		t.Fatalf("BackupOnly: %v", err)
	}
	backups, err := st.SafetyBackups(f.rel)
	if err != nil || len(backups) != 1 {
		t.Fatalf("SafetyBackups = %d / %v, want one backup", len(backups), err)
	}
	if len(backups[0].Manifest.ManagedEntries) != 0 {
		t.Fatalf("BackupOnly managed entries = %+v, want none", backups[0].Manifest.ManagedEntries)
	}
}

func TestBackupPreparedMutationRefusesInvalidInputsWithoutRetentionChanges(t *testing.T) {
	for _, tc := range []struct {
		name string
	}{
		{name: "expected_generation"},
		{name: "expected_digest"},
		{name: "invalid_entry"},
		{name: "duplicate_entries"},
		{name: "root_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.writeAggregate(priorContent)
			st := f.store()
			for i := 0; i < SafetyBackupRetention; i++ {
				if _, err := st.BackupOnly(f.rel, f.absFile, ReasonSync); err != nil {
					t.Fatalf("seed BackupOnly %d: %v", i, err)
				}
			}
			aggregateBefore, aggregateInfo := fileSnapshot(t, f.absFile)
			backupsBefore := snapshotRetainedSafetyBackups(t, st, f.rel)
			mutation := Mutation{
				Rel: f.rel, AbsFile: f.absFile, NextBytes: []byte(nextContent), Entries: []Entry{preparedHookEntry()}, Reason: ReasonSync,
				ExpectPriorGeneration: 0, ExpectPriorDigest: Digest(aggregateBefore),
			}
			switch tc.name {
			case "expected_generation":
				mutation.ExpectPriorGeneration = 1
			case "expected_digest":
				mutation.ExpectPriorDigest = Digest([]byte("different prior bytes"))
			case "invalid_entry":
				mutation.Entries[0].SourceDigest = "not-a-digest"
			case "duplicate_entries":
				mutation.Entries = append(mutation.Entries, mutation.Entries[0])
			case "root_mismatch":
				mutation.AbsFile = filepath.Join(t.TempDir(), "outside.json")
			}
			_, err := st.BackupPreparedMutation(mutation)
			if err == nil {
				t.Fatal("BackupPreparedMutation accepted an invalid mutation")
			}
			if tc.name == "expected_generation" || tc.name == "expected_digest" {
				if !errors.Is(err, ErrGenerationConflict) {
					t.Fatalf("error = %v, want ErrGenerationConflict", err)
				}
			}
			if tc.name == "invalid_entry" || tc.name == "duplicate_entries" {
				coded, ok := diag.AsCodedError(err)
				if !ok || coded.Code != diag.CodeOwnershipStateUnsafeValue {
					t.Fatalf("error = %v, want %s", err, diag.CodeOwnershipStateUnsafeValue)
				}
			}
			assertOwnershipFileUnchanged(t, f.absFile, aggregateBefore, aggregateInfo)
			assertRetainedSafetyBackupsUnchanged(t, st, f.rel, backupsBefore)
			if fileExists(t, st.StateFile()) || fileExists(t, st.JournalFile()) {
				t.Fatal("refused BackupPreparedMutation published ownership state or a journal")
			}
		})
	}
}

// "Retain the five newest backups per canonical output file."
func TestSafetyBackupRetainsExactlyFiveVersionsPerFile(t *testing.T) {
	f := newFixture(t)
	f.writeAggregate("{\n  \"mcpServers\": {}\n}\n")
	st := f.store()

	var wantNewest []string
	for i := 1; i <= 8; i++ {
		content := fmt.Sprintf("{\n  \"mcpServers\": {\"s%d\": {}}\n}\n", i)
		mustApply(t, st, Mutation{Rel: f.rel, AbsFile: f.absFile, NextBytes: []byte(content),
			Entries: []Entry{mcpEntry(fmt.Sprintf("s%d", i), "generated-server", "{}")}, Reason: ReasonSync})
		wantNewest = append(wantNewest, content)
	}

	backups, err := st.SafetyBackups(f.rel)
	if err != nil {
		t.Fatalf("SafetyBackups: %v", err)
	}
	if len(backups) != SafetyBackupRetention {
		t.Fatalf("retained %d safety backups, want %d", len(backups), SafetyBackupRetention)
	}
	// The retained set is the NEWEST five, oldest first. Generation N's backup
	// holds generation N-1's bytes, so generations 4..8 retain contents 3..7.
	for i, b := range backups {
		wantContent := wantNewest[len(wantNewest)-SafetyBackupRetention+i-1]
		raw, err := b.RawBytes()
		if err != nil {
			t.Fatalf("RawBytes: %v", err)
		}
		if string(raw) != wantContent {
			t.Fatalf("retained backup[%d] = %q, want %q", i, raw, wantContent)
		}
		if b.Manifest.Generation != uint64(4+i) {
			t.Fatalf("retained backup[%d] generation = %d, want %d", i, b.Manifest.Generation, 4+i)
		}
	}

	// Bytes and manifests are pruned as a pair: an orphaned manifest would be
	// evidence with no bytes behind it.
	dir := st.SafetyBackupDir(f.rel)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	baks, metas := 0, 0
	for _, e := range entries {
		switch {
		case strings.HasSuffix(e.Name(), metaSuffix):
			metas++
		case strings.HasSuffix(e.Name(), backupSuffix):
			baks++
		default:
			t.Fatalf("unexpected file in the safety backup directory: %s", e.Name())
		}
	}
	if baks != SafetyBackupRetention || metas != SafetyBackupRetention {
		t.Fatalf("backup/manifest counts = %d/%d, want %d/%d", baks, metas, SafetyBackupRetention, SafetyBackupRetention)
	}
}

// Retention is per canonical output file, not per root.
func TestSafetyBackupRetentionIsPerCanonicalOutputFile(t *testing.T) {
	f := newFixture(t)
	st := f.store()
	other := "hooks.v1.json"
	otherAbs := filepath.Join(f.targetRoot, other)

	for i := 0; i < 7; i++ {
		mustApply(t, st, Mutation{Rel: f.rel, AbsFile: f.absFile,
			NextBytes: []byte(fmt.Sprintf(`{"mcpServers":{"s%d":{}}}`, i)),
			Entries:   []Entry{mcpEntry(fmt.Sprintf("s%d", i), "r", "{}")}, Reason: ReasonSync})
	}
	mustApply(t, st, Mutation{Rel: other, AbsFile: otherAbs, NextBytes: []byte(`{"PreToolUse":[]}`),
		Entries: []Entry{hookEntry("PreToolUse", "guard", "{}")}, Reason: ReasonSync})

	mcpBackups, err := st.SafetyBackups(f.rel)
	if err != nil {
		t.Fatal(err)
	}
	hookBackups, err := st.SafetyBackups(other)
	if err != nil {
		t.Fatal(err)
	}
	if len(mcpBackups) != SafetyBackupRetention {
		t.Fatalf("mcp backups = %d, want %d", len(mcpBackups), SafetyBackupRetention)
	}
	if len(hookBackups) != 1 {
		t.Fatalf("hook backups = %d, want 1: retention must not be shared between files", len(hookBackups))
	}
	if st.SafetyBackupDir(f.rel) == st.SafetyBackupDir(other) {
		t.Fatal("two canonical output files share one backup directory")
	}
}

// A failed mandatory backup REFUSES the mutation rather than proceeding.
func TestApplyRefusesWhenTheMandatoryBackupCannotBeWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	f := newFixture(t)
	f.writeAggregate(priorContent)
	st := f.store()

	// Make the safety-backups root unwritable.
	safetyRoot := filepath.Join(st.StateRoot(), safetyDirName)
	if err := os.MkdirAll(safetyRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(safetyRoot, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(safetyRoot, 0o700) })

	_, err := st.Apply(Mutation{Rel: f.rel, AbsFile: f.absFile, NextBytes: []byte(nextContent),
		Entries: []Entry{mcpEntry("generated", "g", `{"command":"new"}`)}, Reason: ReasonSync})
	coded, ok := diag.AsCodedError(err)
	if !ok {
		t.Fatalf("Apply error %T is not a *diag.CodedError: %v", err, err)
	}
	if coded.Code != diag.CodeOwnershipSafetyBackup {
		t.Fatalf("code = %q, want %q", coded.Code, diag.CodeOwnershipSafetyBackup)
	}
	if coded.Severity != diag.SeverityError {
		t.Fatalf("severity = %v, want error", coded.Severity)
	}
	if coded.Source.File != f.rel {
		t.Fatalf("source file = %q, want %q", coded.Source.File, f.rel)
	}
	if got, _ := f.readAggregate(); got != priorContent {
		t.Fatalf("aggregate = %q, want it untouched when the mandatory backup failed", got)
	}
	assertGeneration(t, st, 0)
	assertJournalPhase(t, st, "")
}

// A malformed aggregate is backed up as-is: "Malformed JSON is safety-backed up
// before parsing, left unchanged". The store never parses the prior bytes, so
// this is true by construction; the test pins it.
func TestSafetyBackupPreservesMalformedBytesVerbatim(t *testing.T) {
	f := newFixture(t)
	const malformed = "{\n  \"mcpServers\": { // truncated on purpose\n"
	f.writeAggregate(malformed)
	st := f.store()
	res := mustApply(t, st, Mutation{Rel: f.rel, AbsFile: f.absFile, NextBytes: []byte(`{"mcpServers":{}}`),
		Entries: nil, Reason: ReasonSync})
	raw, err := os.ReadFile(res.BackupPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != malformed {
		t.Fatalf("backup = %q, want the malformed bytes verbatim %q", raw, malformed)
	}
}

// A manifest whose bytes are gone, or whose provenance is unreadable, is not
// evidence and must be ignored rather than trusted.
func TestSafetyBackupsSkipsRecordsWithoutUsableProvenance(t *testing.T) {
	f := newFixture(t)
	f.writeAggregate(priorContent)
	st := f.store()
	res := mustApply(t, st, Mutation{Rel: f.rel, AbsFile: f.absFile, NextBytes: []byte(nextContent),
		Entries: []Entry{mcpEntry("generated", "g", `{"command":"new"}`)}, Reason: ReasonSync})

	if err := os.Remove(metaPathFor(res.BackupPath)); err != nil {
		t.Fatal(err)
	}
	backups, err := st.SafetyBackups(f.rel)
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 0 {
		t.Fatalf("SafetyBackups returned %d records with no manifest, want 0", len(backups))
	}
}

func TestSafetyBackupsForAnUntouchedFileIsEmpty(t *testing.T) {
	f := newFixture(t)
	backups, err := f.store().SafetyBackups("never-written.json")
	if err != nil {
		t.Fatalf("SafetyBackups: %v", err)
	}
	if len(backups) != 0 {
		t.Fatalf("backups = %d, want 0", len(backups))
	}
}

// Orphan removal needs BOTH explicit confirmation and a fresh backup.
func TestOrphanRemovalRequiresConfirmationAndTakesAFreshBackup(t *testing.T) {
	f := newFixture(t)
	f.writeAggregate(priorContent)
	st := f.store()

	_, err := st.Apply(Mutation{Rel: f.rel, AbsFile: f.absFile, NextBytes: []byte(nextContent), Reason: ReasonOrphanRemoval})
	if !errors.Is(err, ErrConfirmationRequired) {
		t.Fatalf("unconfirmed orphan removal error = %v, want ErrConfirmationRequired", err)
	}
	if got, _ := f.readAggregate(); got != priorContent {
		t.Fatalf("aggregate = %q, want it untouched by a refused removal", got)
	}
	if backups, _ := st.SafetyBackups(f.rel); len(backups) != 0 {
		t.Fatalf("a refused removal wrote %d backups, want 0", len(backups))
	}

	res := mustApply(t, st, Mutation{Rel: f.rel, AbsFile: f.absFile, NextBytes: []byte(nextContent),
		Reason: ReasonOrphanRemoval, Confirmed: true})
	backups, err := st.SafetyBackups(f.rel)
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 {
		t.Fatalf("confirmed removal produced %d backups, want 1 fresh backup", len(backups))
	}
	if backups[0].Manifest.Reason != ReasonOrphanRemoval {
		t.Fatalf("manifest reason = %q, want %q", backups[0].Manifest.Reason, ReasonOrphanRemoval)
	}
	raw, err := backups[0].RawBytes()
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != priorContent {
		t.Fatalf("fresh backup = %q, want the bytes present before the removal", raw)
	}
	if res.Generation != 1 {
		t.Fatalf("generation = %d, want 1", res.Generation)
	}
}

func assertGeneration(t *testing.T, st *Store, want uint64) {
	t.Helper()
	rec, err := st.Load()
	if want == 0 {
		if err == nil {
			t.Fatalf("state exists with generation %d, want no state", rec.Generation)
		}
		if !errors.Is(err, ErrStateMissing) {
			t.Fatalf("Load error = %v, want ErrStateMissing", err)
		}
		return
	}
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if rec.Generation != want {
		t.Fatalf("generation = %d, want %d", rec.Generation, want)
	}
}

func assertJournalPhase(t *testing.T, st *Store, want Phase) {
	t.Helper()
	j, err := st.ReadJournal()
	if err != nil {
		t.Fatalf("ReadJournal: %v", err)
	}
	if want == "" {
		if j != nil {
			t.Fatalf("journal exists in phase %q, want no journal", j.Phase)
		}
		return
	}
	if j == nil {
		t.Fatalf("no journal, want phase %q", want)
	}
	if j.Phase != want {
		t.Fatalf("journal phase = %q, want %q", j.Phase, want)
	}
}
