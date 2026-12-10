package artifact

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"math"
	"strings"
	"testing"
)

func writeLimitMember(t *testing.T, tw *tar.Writer, name string, size int) {
	t.Helper()
	writeLimitMemberData(t, tw, name, make([]byte, size))
}

func writeLimitMemberData(t *testing.T, tw *tar.Writer, name string, data []byte) {
	t.Helper()
	if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(data))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
}

// requireArchiveLimitRefusals checks every verification path refuses raw with
// the named limit. A refusal identified as ErrArchiveLimitExceeded proves the
// tripwire entry after the limit was never decoded.
func requireArchiveLimitRefusals(t *testing.T, raw []byte, want string) {
	t.Helper()
	verify := map[string]func() error{
		"VerifyArchiveBytes/placeholder": func() error {
			_, err := VerifyArchiveBytes(raw, ArchiveDigest(raw))
			return err
		},
		"VerifyArchiveBytes/fallback": func() error {
			_, err := VerifyArchiveBytes(raw, archiveDigestPlaceholder)
			return err
		},
		"VerifyFinalAgainstPlaceholder": func() error {
			_, err := VerifyFinalAgainstPlaceholder(raw, CanonicalArtifact{})
			return err
		},
		"DecodeContentArchive": func() error {
			_, err := DecodeContentArchive(raw)
			return err
		},
	}
	for name, run := range verify {
		if err := run(); !errors.Is(err, ErrArchiveLimitExceeded) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %v, want %v naming %q", name, err, ErrArchiveLimitExceeded, want)
		}
	}
}

// spec: marketplace-api/verified-archive-decoding-stops-at-the-archive-limits
func TestVerifiedArchiveDecodingRefusesADeclaredSizeThatWouldOverflowTheTotal(t *testing.T) {
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	writeLimitMember(t, tw, "unknown/first", 1024)
	if err := tw.WriteHeader(&tar.Header{Name: "unknown/huge", Typeflag: tar.TypeReg, Mode: 0o644, Size: math.MaxInt64 - 512}); err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	gw := gzip.NewWriter(&raw)
	if _, err := gw.Write(archive.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	requireArchiveLimitRefusals(t, raw.Bytes(), "total archive size")
}
