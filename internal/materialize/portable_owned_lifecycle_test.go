package materialize

import (
	"os"
	"path/filepath"
	"testing"
)

func changePortableModeSourceBody(t *testing.T, source, body string) {
	t.Helper()
	path := filepath.Join(source, "SKILL.md")
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
}
