package config

import (
	"os"
	"testing"
)

func readConfigString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config %q: %v", path, err)
	}
	return string(data)
}
