package materialize

import (
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"os"
	"path/filepath"
	"testing"
)

// nativeHookDigest returns the hook/v2 identity digest and canonical value
// digest the inspector must derive for the rule, matching the identity the
// future native writer records.
func nativeHookDigest(t *testing.T, event, rule string) (identity, valueDigest string) {
	t.Helper()
	canonical, err := canonicalOwnedJSON([]byte(rule))
	if err != nil {
		t.Fatal(err)
	}
	valueDigest = ownership.Digest(canonical)
	return ownership.HookIdentityDigest(event, valueDigest), valueDigest
}

// nativeHookProofEntry builds the durable record the future native writer
// stores for one emitted rule: the hook/v2 identity over the NATIVE event
// and canonical native rule bytes, the ownership resource name, and the
// version-1 source-hook fingerprint.
func nativeHookProofEntry(t *testing.T, event, rule, resource, sourceDigest string) ownership.Entry {
	t.Helper()
	identity, valueDigest := nativeHookDigest(t, event, rule)
	return ownership.Entry{
		Kind:           ownership.KindHook,
		Container:      event,
		IdentityDigest: identity,
		ValueDigest:    valueDigest,
		Resource:       resource,
		SourceDigest:   sourceDigest,
	}
}

// seedNativeProof records ownership at the layout's file under root, using
// the same mutation path a writer takes: it writes the file and the durable
// entries, including each entry's source-hook digest, in one apply.
func seedNativeProof(t *testing.T, root string, layout nativeHookLayout, body []byte, entries ...ownership.Entry) {
	t.Helper()
	abs := filepath.Join(root, filepath.FromSlash(layout.rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := ownership.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	var priorDigest string
	if current, err := ownership.ReadAggregateFile(abs); err == nil {
		priorDigest = ownership.Digest(current)
	}
	_, err = store.Apply(ownership.Mutation{
		Rel:               layout.rel,
		AbsFile:           abs,
		NextBytes:         body,
		ExpectPriorDigest: priorDigest,
		Entries:           entries,
		Reason:            ownership.ReasonSync,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func writeNativeFile(t *testing.T, root string, layout nativeHookLayout, body []byte) string {
	t.Helper()
	abs := filepath.Join(root, filepath.FromSlash(layout.rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, body, 0o644); err != nil {
		t.Fatal(err)
	}
	return abs
}
