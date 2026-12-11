package materialize

import (
	"os"
	"testing"
)

func assertCleanupBytes(t *testing.T, path, want string) {
	t.Helper()
	if data, err := os.ReadFile(path); err != nil || string(data) != want {
		t.Fatalf("bytes at %s = %q, %v; want %q", path, data, err, want)
	}
}
