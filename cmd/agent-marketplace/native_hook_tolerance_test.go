package main

import (
	"bytes"
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"os"
	"path/filepath"
	"testing"
)

// seedNativeHookProof writes the target's documented native hook file and the
// durable ownership record exactly as the future native writer (#403) leaves
// them: each entry's hook/v2 identity over the native event and canonical
// rule bytes, its ownership resource name, and the version-1 source-hook
// fingerprint.
func seedNativeHookProof(t *testing.T, nativeRoot, rel, body string, entries ...ownership.Entry) {
	t.Helper()
	abs := filepath.Join(nativeRoot, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := ownership.Open(nativeRoot)
	if err != nil {
		t.Fatal(err)
	}
	var priorDigest string
	if current, err := ownership.ReadAggregateFile(abs); err == nil {
		priorDigest = ownership.Digest(current)
	}
	if _, err := store.Apply(ownership.Mutation{
		Rel:               rel,
		AbsFile:           abs,
		NextBytes:         []byte(body),
		ExpectPriorDigest: priorDigest,
		Entries:           entries,
		Reason:            ownership.ReasonSync,
	}); err != nil {
		t.Fatal(err)
	}
}

// nativeHookProofEntry builds the durable record the future native writer
// stores for one emitted native rule.
func nativeHookProofEntry(t *testing.T, event, rule, resource, sourceDigest string) ownership.Entry {
	t.Helper()
	var value any
	decoder := json.NewDecoder(bytes.NewReader([]byte(rule)))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		t.Fatal(err)
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	valueDigest := ownership.Digest(canonical)
	return ownership.Entry{
		Kind:           ownership.KindHook,
		Container:      event,
		IdentityDigest: ownership.HookIdentityDigest(event, valueDigest),
		ValueDigest:    valueDigest,
		Resource:       resource,
		SourceDigest:   sourceDigest,
	}
}
