package ownership

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

var (
	hookSatisfactionFPAlpha = "sha256:" + strings.Repeat("a", 64)
	hookSatisfactionFPBeta  = "sha256:" + strings.Repeat("b", 64)
)

const (
	hookSatisfactionValueA = `{"command":"echo alpha","matcher":"Bash","type":"command"}`
)

func fixtureHookSatisfaction(event, value string, sources ...HookSourceEvidence) HookSatisfaction {
	valueDigest := Digest([]byte(value))
	return HookSatisfaction{
		Container:      event,
		IdentityDigest: HookIdentityDigest(event, valueDigest),
		ValueDigest:    valueDigest,
		Sources:        append([]HookSourceEvidence(nil), sources...),
	}
}

func satisfactionJSONString(value string) string {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func rawHookSourceEvidence(t *testing.T, sources []HookSourceEvidence) string {
	t.Helper()
	parts := make([]string, 0, len(sources))
	for _, source := range sources {
		parts = append(parts, `{"resource":`+satisfactionJSONString(source.Resource)+`,"source_digest":`+satisfactionJSONString(source.SourceDigest)+`}`)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func rawHookSatisfaction(t *testing.T, satisfaction HookSatisfaction) string {
	t.Helper()
	return rawHookSatisfactionFields(
		satisfactionJSONString(satisfaction.Container),
		satisfactionJSONString(satisfaction.IdentityDigest),
		satisfactionJSONString(satisfaction.ValueDigest),
		rawHookSourceEvidence(t, satisfaction.Sources),
	)
}

func rawHookSatisfactionFields(container, identity, value, sources string) string {
	return `{"container":` + container + `,"identity_digest":` + identity + `,"value_digest":` + value + `,"sources":` + sources + `}`
}

func rawHookSatisfactionFileState(entries, satisfactions string) string {
	return `{"content_digest":"","entries":` + entries + `,"hook_satisfactions":` + satisfactions + `}`
}

func newHookSatisfactionStore(t *testing.T, native string) (*fixture, *Store) {
	t.Helper()
	f := newFixture(t)
	f.writeAggregate(native)
	return f, f.store()
}

func assertOwnershipFileUnchanged(t *testing.T, path string, before []byte, beforeInfo os.FileInfo) {
	t.Helper()
	after, afterInfo := fileSnapshot(t, path)
	if !bytes.Equal(before, after) || beforeInfo.Mode() != afterInfo.Mode() || !beforeInfo.ModTime().Equal(afterInfo.ModTime()) {
		t.Fatalf("read-only inspection changed %s", path)
	}
}

// spec: hook-native-location-tolerance/satisfaction-only-state-remains-unowned
func TestHookSatisfactionOnlyStateRemainsUnowned(t *testing.T) {
	f, st := newHookSatisfactionStore(t, `{"hooks":{"PreToolUse":[{"matcher":"Execute","hooks":[{"type":"command","command":"echo handwritten"}]}]}}`)
	satisfaction := fixtureHookSatisfaction("PreToolUse", hookSatisfactionValueA,
		HookSourceEvidence{Resource: "beta", SourceDigest: hookSatisfactionFPBeta},
		HookSourceEvidence{Resource: "alpha", SourceDigest: hookSatisfactionFPAlpha},
	)
	writeRawFileState(t, st, f.rel, rawHookSatisfactionFileState("[]", "["+rawHookSatisfaction(t, satisfaction)+"]"))
	stateBefore, stateInfo := fileSnapshot(t, st.StateFile())
	nativeBefore, nativeInfo := fileSnapshot(t, f.absFile)
	proof, err := st.Proof(f.rel)
	if err != nil {
		t.Fatalf("Proof: %v", err)
	}
	if proof.OwnedCount() != 0 || len(proof.OwnedIDs()) != 0 {
		t.Fatalf("satisfaction-only state exposes owned entries: count=%d ids=%v", proof.OwnedCount(), proof.OwnedIDs())
	}
	wantID := EntryID{Kind: KindHook, Container: "PreToolUse", IdentityDigest: satisfaction.IdentityDigest}
	if got := satisfaction.ID(); got != wantID {
		t.Fatalf("satisfaction ID = %+v, want %+v", got, wantID)
	}
	if proof.Classify(wantID, satisfaction.ValueDigest) != StatusUnmanaged {
		t.Fatal("satisfaction-only evidence granted ownership")
	}
	_, hasResource := proof.Resource(wantID)
	_, hasSourceDigest := proof.SourceDigest(wantID)
	if hasResource || hasSourceDigest || proof.HasHookSource(wantID, "alpha", hookSatisfactionFPAlpha) ||
		proof.HasHookSource(wantID, "beta", hookSatisfactionFPBeta) {
		t.Fatal("satisfaction-only evidence widened the owned-only APIs")
	}
	view := proof.HookSatisfactions()
	if len(view) != 1 || view[0].ID() != wantID || view[0].ValueDigest != satisfaction.ValueDigest ||
		!reflect.DeepEqual(view[0].Sources, []HookSourceEvidence{
			{Resource: "alpha", SourceDigest: hookSatisfactionFPAlpha},
			{Resource: "beta", SourceDigest: hookSatisfactionFPBeta},
		}) {
		t.Fatalf("satisfaction view = %+v", view)
	}
	drift := Classify(proof, []EntryValue{{ID: wantID, ValueDigest: satisfaction.ValueDigest}}, nil)
	if len(drift.Clean) != 0 || len(drift.Drifted) != 0 || len(drift.Stale) != 0 ||
		len(drift.Unmanaged) != 1 || drift.Unmanaged[0] != wantID || len(drift.Collisions) != 0 {
		t.Fatalf("satisfaction-only entry affected ownership classification: %+v", drift)
	}
	if _, err := st.Proof(f.rel); err != nil {
		t.Fatalf("repeated Proof: %v", err)
	}
	assertOwnershipFileUnchanged(t, st.StateFile(), stateBefore, stateInfo)
	assertOwnershipFileUnchanged(t, f.absFile, nativeBefore, nativeInfo)
}

// spec: hook-native-location-tolerance/old-records-remain-readable-without-satisfaction-fields
func TestHookSatisfactionOldRecordsRemainReadableWithoutSatisfactionFields(t *testing.T) {
	hook := hookEntry("PreToolUse", "alpha", hookSatisfactionValueA)
	hook.SourceDigest = hookSatisfactionFPAlpha
	hook.SourceEvidence = []HookSourceEvidence{{Resource: "beta", SourceDigest: hookSatisfactionFPBeta}}
	mcp := mcpEntry("docs", "docs-server", `{"command":"echo docs"}`)
	entriesJSON, err := json.Marshal([]Entry{hook, mcp})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name            string
		satisfactionRaw string
	}{
		{name: "absent"},
		{name: "null", satisfactionRaw: "null"},
		{name: "empty", satisfactionRaw: "[]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, st := newHookSatisfactionStore(t, `{"hooks":{"PreToolUse":[]}}`)
			if tc.satisfactionRaw == "" {
				writeRawState(t, st, f.rel, string(entriesJSON))
			} else {
				writeRawFileState(t, st, f.rel, rawHookSatisfactionFileState(string(entriesJSON), tc.satisfactionRaw))
			}
			stateBefore, stateInfo := fileSnapshot(t, st.StateFile())
			proof, err := st.Proof(f.rel)
			if err != nil {
				t.Fatalf("Proof: %v", err)
			}
			if proof.OwnedCount() != 2 || len(proof.OwnedIDs()) != 2 || len(proof.HookSatisfactions()) != 0 {
				t.Fatalf("old proof changed: owned=%v satisfactions=%v", proof.OwnedIDs(), proof.HookSatisfactions())
			}
			if status := proof.Classify(hook.ID(), hook.ValueDigest); status != StatusOwnedClean {
				t.Fatalf("old hook status = %v, want owned-clean", status)
			}
			if !proof.HasHookSource(hook.ID(), "alpha", hookSatisfactionFPAlpha) ||
				!proof.HasHookSource(hook.ID(), "beta", hookSatisfactionFPBeta) ||
				proof.HasHookSource(hook.ID(), "alpha", hookSatisfactionFPBeta) {
				t.Fatal("existing scalar/multi-source hook evidence changed meaning")
			}
			if resource, ok := proof.Resource(mcp.ID()); !ok || resource != "docs-server" {
				t.Fatalf("existing MCP resource = %q, %v", resource, ok)
			}
			var zero Proof
			if zero.OwnedCount() != 0 || len(zero.HookSatisfactions()) != 0 {
				t.Fatal("zero Proof exposed state")
			}
			assertOwnershipFileUnchanged(t, st.StateFile(), stateBefore, stateInfo)
		})
	}
}
