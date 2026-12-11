package materialize

import (
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"path/filepath"
	"testing"
)

func nativeHookMetadataTarget(t *testing.T, tc nativeHookJSONLayoutCase, repoRoot, home, codexHome string) (outputKey, string, ownedJSONFileSpec, string) {
	t.Helper()
	key := outputKey{target: tc.target, machineScope: tc.machineScope}
	destination, spec, err := nativeHookJSONLayout(key, repoRoot)
	if err != nil {
		t.Fatal("native hook layout did not resolve")
	}
	wantRoot, err := ownership.CanonicalRoot(tc.root(repoRoot, home, codexHome))
	if err != nil {
		t.Fatal("expected root could not be canonicalized")
	}
	gotRoot, err := ownership.CanonicalRoot(destination.Root)
	if err != nil || gotRoot != wantRoot || spec.rel != tc.rel {
		t.Fatal("native hook layout differs from the independent expectation")
	}
	return key, wantRoot, spec, filepath.Join(wantRoot, filepath.FromSlash(tc.rel))
}

func nativeHookMetadataStore(t *testing.T, root string) *ownership.Store {
	t.Helper()
	store, err := ownership.Open(root)
	if err != nil {
		t.Fatalf("open native ownership store: %v", err)
	}
	return store
}

func nativeHookMetadataProof(t *testing.T, store *ownership.Store, rel string) ownership.Proof {
	t.Helper()
	proof, err := store.Proof(rel)
	if err != nil {
		t.Fatalf("Proof: %v", err)
	}
	return proof
}
