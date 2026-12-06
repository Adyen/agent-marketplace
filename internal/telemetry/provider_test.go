package telemetry

import (
	"os"
	"path/filepath"
	"testing"
)

// spec: telemetry/installation-identity-persists-privately-and-resets
func TestInstallationIDPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "telemetry", "installation-id")

	id, err := LoadInstallationID(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(id) != 64 {
		t.Fatalf("expected 64 hex chars, got %d: %q", len(id), id)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected file mode 0o600, got 0o%o", info.Mode().Perm())
	}

	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("expected dir mode 0o700, got 0o%o", dirInfo.Mode().Perm())
	}

	// Re-loading should return the same ID.
	id2, err := LoadInstallationID(path)
	if err != nil {
		t.Fatalf("load2: %v", err)
	}
	if id2 != id {
		t.Fatalf("id changed: %q -> %q", id, id2)
	}
}
