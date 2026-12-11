package artifact

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"strings"
	"testing"
	"time"
)

// spec: marketplace-api/canonical-artifact-round-trip
// spec: marketplace-api/payload-contains-resource-name
// spec: marketplace-api/archive-digest-verification-catches-archive-tampering
func TestCanonicalArtifactRoundTripForKinds(t *testing.T) {
	cases := []struct {
		name string
		r    ir.Resource
	}{
		{"skill", ir.NewSkill("review", "Review code", "Review the code carefully.", []string{"user"}, nil, ir.SourceRef{})},
		{"command", ir.NewCommand("lint", "Lint", "echo lint", nil, ir.SourceRef{})},
		{"subagent", ir.NewSubagent("planner", "Plan", "body", "sonnet", nil, "", nil, "", nil, ir.SourceRef{})},
		{"hook", ir.NewHook("pre-tool", "PreToolUse", "echo", "command", nil, ir.SourceRef{})},
		{"mcpserver", ir.NewMcpServer("server", "npx", []string{"-y", "@server"}, nil, nil, ir.SourceRef{})},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, err := FromIR(tc.r)
			if err != nil {
				t.Fatalf("FromIR: %v", err)
			}
			if a.Manifest.Kind != tc.name {
				t.Fatalf("kind = %q, want %q", a.Manifest.Kind, tc.name)
			}
			if a.Manifest.Name != tc.r.Name() {
				t.Fatalf("name = %q, want %q", a.Manifest.Name, tc.r.Name())
			}
			if !strings.Contains(string(a.Payload), tc.r.Name()) {
				t.Fatalf("payload missing resource name: %s", a.Payload)
			}

			raw := a.rawArchive
			a2, raw2, err := Decode(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if !bytes.Equal(a.Payload, a2.Payload) {
				t.Fatalf("payload mismatch")
			}
			if a2.Manifest.ArchiveDigest != a.Manifest.ArchiveDigest {
				t.Fatalf("archive digest mismatch: %s vs %s", a2.Manifest.ArchiveDigest, a.Manifest.ArchiveDigest)
			}
			if err := a2.VerifyArchiveDigest(raw2); err != nil {
				t.Fatalf("VerifyArchiveDigest: %v", err)
			}
			if err := a2.VerifyContentDigest(); err != nil {
				t.Fatalf("VerifyContentDigest: %v", err)
			}
			if err := a2.ValidateArchive(nil); err != nil {
				t.Fatalf("ValidateArchive: %v", err)
			}
		})
	}
}

// spec: marketplace-api/unsafe-entry-name-is-not-echoed
func TestCanonicalArtifactDecodeRejectionOmitsEntryName(t *testing.T) {
	for name, reason := range map[string]string{
		"/etc/unsafe-entry":          "absolute",
		"foo/../../etc/unsafe-entry": "traversal",
	} {
		raw := writeTarGz(t, func(tw *tar.Writer) {
			if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644}); err != nil {
				t.Fatalf("WriteHeader: %v", err)
			}
		})
		_, _, err := Decode(bytes.NewReader(raw))
		if err == nil || !strings.Contains(err.Error(), reason) || strings.Contains(err.Error(), "unsafe-entry") {
			t.Fatalf("Decode(%q) error = %v, want %s rejection without the entry name", name, err, reason)
		}
	}
}

// spec: marketplace-api/security-rejection-during-decode
func TestCanonicalArtifactDecodeRejectsDeviceFiles(t *testing.T) {
	raw := writeTarGz(t, func(tw *tar.Writer) {
		hdr := &tar.Header{
			Name:     "dev/block",
			Typeflag: tar.TypeBlock,
			Mode:     0o644,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("WriteHeader: %v", err)
		}
	})

	if _, _, err := Decode(bytes.NewReader(raw)); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("expected device file rejection, got %v", err)
	}
}

// spec: marketplace-api/archive-digest-verification-catches-archive-tampering
func TestCanonicalArtifactVerifyRejectsBadArchiveDigest(t *testing.T) {
	a, err := FromIR(ir.NewSkill("review", "Review", "body", nil, nil, ir.SourceRef{}))
	if err != nil {
		t.Fatalf("FromIR: %v", err)
	}

	// Mutate the stored archive digest to a different valid-looking value.
	a.Manifest.ArchiveDigest = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
	if err := a.VerifyArchiveDigest(a.rawArchive); err == nil || !strings.Contains(err.Error(), "archive digest mismatch") {
		t.Fatalf("expected archive digest mismatch, got %v", err)
	}

	// Keep a valid manifest but corrupt the raw archive bytes.
	good, err := FromIR(ir.NewSkill("review", "Review", "body", nil, nil, ir.SourceRef{}))
	if err != nil {
		t.Fatalf("FromIR: %v", err)
	}
	badRaw := append([]byte(nil), good.rawArchive...)
	badRaw = append(badRaw, 0xff)
	if err := good.VerifyArchiveDigest(badRaw); err == nil || !strings.Contains(err.Error(), "raw archive bytes do not match") {
		t.Fatalf("expected raw archive mismatch, got %v", err)
	}
}

// spec: marketplace-api/oversized-resource-rejection
func TestCanonicalArtifactValidateRejectsOversizedPayload(t *testing.T) {
	a, err := FromIR(ir.NewSkill("review", "Review", "body", nil, nil, ir.SourceRef{}))
	if err != nil {
		t.Fatalf("FromIR: %v", err)
	}

	limits := &ArchiveLimits{
		MaxPayloadBytes: 1,
		MaxAssetFiles:   256,
		MaxAssetBytes:   2 * 1024 * 1024,
	}
	if err := a.ValidateArchive(limits); err == nil || !strings.Contains(err.Error(), "payload exceeds") {
		t.Fatalf("expected oversized payload rejection, got %v", err)
	}
}

// writeTarGz creates a gzip-compressed tar archive using prepare to populate it.
func writeTarGz(t *testing.T, prepare func(tw *tar.Writer)) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		t.Fatalf("gzip writer: %v", err)
	}
	gw.Name = ""
	gw.Comment = ""
	gw.Extra = nil
	gw.ModTime = time.Time{}
	gw.OS = 0xff

	tw := tar.NewWriter(gw)
	prepare(tw)

	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}
