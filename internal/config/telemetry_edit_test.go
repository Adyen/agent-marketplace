package config

import (
	"os"
	"path/filepath"
	"testing"
)

func setupUserConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	path, err := GlobalConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, []byte("apiVersion: agent-marketplace/v4\nharnesses:\n  - factory\n"))
	return path
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
