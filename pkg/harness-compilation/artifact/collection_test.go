package artifact

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

// spec: marketplace-api/collection-manifest-round-trip
func TestCollectionManifestRoundTrip(t *testing.T) {
	col := ir.NewCollection("defaults", "1.0.0", "Default collection", []ir.CollectionMember{
		{Kind: ir.KindSkill, Name: "review"},
		{Kind: ir.KindCommand, Name: "lint"},
	}, []string{"base"}, nil, ir.SourceRef{})

	m, err := CollectionFromIR(col)
	if err != nil {
		t.Fatalf("CollectionFromIR: %v", err)
	}

	payload, digest, err := EncodeCollectionManifest(m)
	if err != nil {
		t.Fatalf("EncodeCollectionManifest: %v", err)
	}

	got, payload2, err := DecodeCollectionManifest(bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("DecodeCollectionManifest: %v", err)
	}

	// The payload must be the compact canonical encoding: re-encode the decoded
	// manifest with a fresh compact encoder and require the exact same bytes, so
	// any whitespace outside string values (indentation, spaces between tokens)
	// fails here.
	var compact bytes.Buffer
	encoder := json.NewEncoder(&compact)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "")
	if err := encoder.Encode(got); err != nil {
		t.Fatalf("re-encode collection manifest: %v", err)
	}
	if want := bytes.TrimRight(compact.Bytes(), "\n"); !bytes.Equal(payload, want) {
		t.Fatalf("collection manifest payload is not the compact canonical encoding:\n got: %q\nwant: %q", payload, want)
	}

	if got.ContentDigest != digest {
		t.Fatalf("digest mismatch: %s vs %s", got.ContentDigest, digest)
	}

	if err := VerifyCollectionManifest(got, payload2); err != nil {
		t.Fatalf("VerifyCollectionManifest: %v", err)
	}
}

// spec: marketplace-api/deterministic-ordering
func TestCollectionManifestDeterministic(t *testing.T) {
	col := ir.NewCollection("defaults", "1.0.0", "Default collection", []ir.CollectionMember{
		{Kind: ir.KindSkill, Name: "b"},
		{Kind: ir.KindSkill, Name: "a"},
	}, []string{"z", "a"}, nil, ir.SourceRef{})

	m, err := CollectionFromIR(col)
	if err != nil {
		t.Fatalf("CollectionFromIR: %v", err)
	}

	payload1, digest1, err := EncodeCollectionManifest(m)
	if err != nil {
		t.Fatalf("EncodeCollectionManifest: %v", err)
	}

	payload2, digest2, err := EncodeCollectionManifest(m)
	if err != nil {
		t.Fatalf("EncodeCollectionManifest: %v", err)
	}

	if digest1 != digest2 {
		t.Fatalf("collection manifest not deterministic: %s vs %s", digest1, digest2)
	}
	if !bytes.Equal(payload1, payload2) {
		t.Fatalf("collection payload not deterministic")
	}
}

// spec: marketplace-api/content-digest-excludes-the-digest-field
func TestCollectionManifestContentDigestExcludesDigest(t *testing.T) {
	col := ir.NewCollection("defaults", "1.0.0", "Default collection", []ir.CollectionMember{
		{Kind: ir.KindSkill, Name: "review"},
	}, nil, nil, ir.SourceRef{})

	m, err := CollectionFromIR(col)
	if err != nil {
		t.Fatalf("CollectionFromIR: %v", err)
	}

	payload, digest, err := EncodeCollectionManifest(m)
	if err != nil {
		t.Fatalf("EncodeCollectionManifest: %v", err)
	}

	// Tamper with the stored digest: verification must fail because the payload
	// (with content_digest cleared) hashes to the original digest, not the tampered one.
	got, _, err := DecodeCollectionManifest(bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("DecodeCollectionManifest: %v", err)
	}
	if got.ContentDigest != digest {
		t.Fatalf("decoded digest = %s, want %s", got.ContentDigest, digest)
	}

	got.ContentDigest = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
	if err := VerifyCollectionManifest(got, payload); err == nil || !strings.Contains(err.Error(), "digest mismatch") {
		t.Fatalf("expected digest mismatch, got %v", err)
	}
}
