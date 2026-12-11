package ownership

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A native writer that emits one canonical native entry for several selected
// sources records each contributing (resource, source fingerprint) pair on
// that entry: the first pair stays in the scalar fields, the rest land in
// source_evidence. HasHookSource must match either form exactly and prove
// nothing else.
// spec: hook-native-location-tolerance/several-selected-sources-share-one-clean-native-entry
// spec: hook-native-location-tolerance/scalar-source-evidence-remains-compatible
func TestHookSourceEvidenceRoundTrip(t *testing.T) {
	f := newFixture(t)
	f.writeAggregate(`{"hooks":{"PreToolUse":[]}}`)
	st := f.store()

	fpA := Digest([]byte("alpha fingerprint material"))
	fpB := Digest([]byte("beta fingerprint material"))

	entry := hookEntry("PreToolUse", "alpha", `{"type":"command"}`)
	entry.SourceDigest = fpA
	entry.SourceEvidence = []HookSourceEvidence{{Resource: "beta", SourceDigest: fpB}}
	mustApply(t, st, Mutation{Rel: f.rel, AbsFile: f.absFile, NextBytes: []byte(`{"hooks":{"PreToolUse":[]}}`), Entries: []Entry{entry}, Reason: ReasonSync})

	proof, err := st.Proof(f.rel)
	if err != nil {
		t.Fatalf("Proof: %v", err)
	}
	for _, tc := range []struct {
		resource, digest string
		want             bool
	}{
		{"alpha", fpA, true},  // scalar pair
		{"beta", fpB, true},   // evidence tuple
		{"alpha", fpB, false}, // cross pairs never match
		{"beta", fpA, false},
		{"gamma", fpA, false}, // unknown resource
		{"alpha", Digest([]byte("other")), false},
		{"alpha", "", false}, // absent digest proves nothing
	} {
		if got := proof.HasHookSource(entry.ID(), tc.resource, tc.digest); got != tc.want {
			t.Fatalf("HasHookSource(%q, %q) = %v, want %v", tc.resource, tc.digest, got, tc.want)
		}
	}
	var zero Proof
	if zero.HasHookSource(entry.ID(), "alpha", fpA) {
		t.Fatal("zero Proof must not prove a source")
	}

	// Scalar-only state written by an older reader stays readable and matches
	// exactly as before; reading it must not add tuples.
	f2 := newFixture(t)
	f2.writeAggregate(`{"hooks":{"PreToolUse":[]}}`)
	st2 := f2.store()
	old := hookEntry("PreToolUse", "alpha", `{"type":"command"}`)
	old.SourceDigest = fpA
	mustApply(t, st2, Mutation{Rel: f2.rel, AbsFile: f2.absFile, NextBytes: []byte(`{"hooks":{"PreToolUse":[]}}`), Entries: []Entry{old}, Reason: ReasonSync})
	proof2, err := st2.Proof(f2.rel)
	if err != nil {
		t.Fatalf("Proof: %v", err)
	}
	if !proof2.HasHookSource(old.ID(), "alpha", fpA) {
		t.Fatal("scalar evidence on a tuple-free entry no longer satisfies")
	}
	if proof2.HasHookSource(old.ID(), "beta", fpB) {
		t.Fatal("scalar-only entry proved an unrecorded contributor")
	}
	raw, err := os.ReadFile(st2.StateFile())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "source_evidence") {
		t.Fatal("reading scalar evidence rewrote state with tuples")
	}

	// An entry with no source evidence at all proves no source.
	f3 := newFixture(t)
	f3.writeAggregate(`{"hooks":{"PreToolUse":[]}}`)
	st3 := f3.store()
	plain := hookEntry("PreToolUse", "alpha", `{"type":"command"}`)
	mustApply(t, st3, Mutation{Rel: f3.rel, AbsFile: f3.absFile, NextBytes: []byte(`{"hooks":{"PreToolUse":[]}}`), Entries: []Entry{plain}, Reason: ReasonSync})
	proof3, err := st3.Proof(f3.rel)
	if err != nil {
		t.Fatalf("Proof: %v", err)
	}
	if proof3.HasHookSource(plain.ID(), "alpha", fpA) {
		t.Fatal("entry without any source evidence proved a source")
	}
	if proof3.HasHookSource(plain.ID(), "alpha", "") {
		t.Fatal("absent digest must never prove a source")
	}
}

// fileSnapshot returns a file's bytes and its stat record for byte/mode/mtime
// comparisons across an operation.
func fileSnapshot(t *testing.T, path string) ([]byte, os.FileInfo) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data, info
}

// writeRawState replaces the store's durable record with verbatim JSON so
// tests can seed shapes Apply would refuse to write (duplicates, aliases,
// wrong member types).
func writeRawState(t *testing.T, st *Store, rel, entriesJSON string) {
	t.Helper()
	writeRawFileState(t, st, rel, `{"content_digest":"","entries":`+entriesJSON+`}`)
}

func writeRawFileState(t *testing.T, st *Store, rel, fileStateJSON string) {
	t.Helper()
	rec := fmt.Sprintf(`{"version":1,"canonical_root":%q,"root_key":%q,"generation":1,"updated_at":"2026-10-01T00:00:00Z","files":{%q:%s}}`,
		st.CanonicalRoot(), st.RootKey(), rel, fileStateJSON)
	if err := os.MkdirAll(filepath.Dir(st.StateFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.StateFile(), []byte(rec), 0o600); err != nil {
		t.Fatal(err)
	}
}
