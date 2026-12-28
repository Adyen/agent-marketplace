package backup

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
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

func TestCreateAcceptsSlashSeparatedMappedFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	file := filepath.Join(t.TempDir(), "native.json")
	if err := os.WriteFile(file, []byte(`{"ok":true}`), 0o640); err != nil {
		t.Fatal(err)
	}
	const key = ".agent-marketplace-native/machine-mcp/native.json"
	managed := ManagedPaths{
		Root:        filepath.Join(t.TempDir(), "absent-ordinary-root"),
		MappedFiles: map[string]string{key: file},
	}
	if err := Create(map[hcc.Target]ManagedPaths{hcc.TargetFactory: managed}); err != nil {
		t.Fatalf("slash-separated mapped file: %v", err)
	}
	listed, err := ListBackups()
	if err != nil || len(listed[hcc.TargetFactory]) != 1 {
		t.Fatalf("mapped archive listing: %v %v", listed, err)
	}
}

func TestCreateRefusesNonregularMappedFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := t.TempDir()
	const key = ".agent-marketplace-native/machine-mcp/native.json"
	managed := ManagedPaths{
		Root:        filepath.Join(t.TempDir(), "absent-ordinary-root"),
		MappedFiles: map[string]string{key: dir},
	}
	if err := Create(map[hcc.Target]ManagedPaths{hcc.TargetFactory: managed}); !errors.Is(err, fsboundary.ErrUnsafeFile) {
		t.Fatalf("mapped directory through Create: got %v, want ErrUnsafeFile", err)
	}
	if entries, err := os.ReadDir(filepath.Join(home, ".agent-marketplace", "backups", "factory")); err == nil && len(entries) != 0 {
		t.Fatalf("unsafe mapped archive residue: %v", entries)
	}
}
