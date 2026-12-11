package materialize

import (
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"path/filepath"
	"testing"
)

func windsurfNativeProof(t *testing.T, repo string) ownership.Proof {
	t.Helper()
	root, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	store, err := ownership.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := store.Proof(".devin/hooks.json")
	if err != nil {
		t.Fatal(err)
	}
	return proof
}

func windsurfHookIdentity(t *testing.T, event, raw string) string {
	t.Helper()
	canonical, err := canonicalOwnedJSON([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	identity, err := ownedJSONHookIdentity(event, canonical)
	if err != nil {
		t.Fatal(err)
	}
	return identity
}

func windsurfProofOwns(proof ownership.Proof, identity string) bool {
	for _, id := range proof.OwnedIDs() {
		if id.IdentityDigest == identity {
			return true
		}
	}
	return false
}
