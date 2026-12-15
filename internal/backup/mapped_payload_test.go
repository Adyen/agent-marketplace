package backup

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
)

func TestWriteArchivePayloadRefusesNonregularMappedFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "native.json")
	if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	const key = ".agent-marketplace-native/native.json"
	if err := writeArchivePayload(io.Discard, nil, nil, map[string]string{key: file}); err != nil {
		t.Fatalf("regular mapped file: %v", err)
	}
	if err := writeArchivePayload(io.Discard, nil, nil, map[string]string{key: dir}); !errors.Is(err, fsboundary.ErrUnsafeFile) {
		t.Fatalf("mapped directory: got %v, want ErrUnsafeFile", err)
	}
}
