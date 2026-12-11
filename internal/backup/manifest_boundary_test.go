package backup

import (
	"errors"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"os"
	"path/filepath"
	"testing"
)

// spec: backup-recovery/codex-manifest-alias-refuses-before-restore
func TestRestoreCodexSetRefusesOversizedManifest(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	parts := []CodexPartition{{ID: "machine-agents", Root: filepath.Join(home, ".agents"), RelPaths: []string{"skills"}}, {ID: "machine-codex", Root: filepath.Join(home, ".codex"), RelPaths: []string{"agents", "hooks.json", "config.toml"}}}
	operation, err := CreateCodexSet(parts)
	if err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(home, ".agent-marketplace", "backups", "codex", operation+".set.json")
	raw, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	oversize := make([]byte, maxCodexManifestBytes+1)
	if err := os.WriteFile(manifest, oversize, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(manifest); err != nil {
		t.Fatal(err)
	}
	if restored, err := RestoreCodexSet(parts); restored != "" || !errors.Is(err, fsboundary.ErrTooLarge) {
		t.Fatalf("oversized manifest authorized restore: %q %v", restored, err)
	}
	if err := os.WriteFile(manifest, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if restored, err := RestoreCodexSet(parts); err != nil || restored != operation {
		t.Fatalf("regular manifest control failed: %q %v", restored, err)
	}
}
