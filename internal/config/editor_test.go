package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// spec: logging/new-user-configuration-omits-logging-overrides
func TestEnsureGlobalConfigCreatesSkeletonWithDefaults(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	globalPath := filepath.Join(homeDir, ".agents", "config.yaml")
	if err := EnsureGlobalConfig(); err != nil {
		t.Fatalf("EnsureGlobalConfig: %v", err)
	}

	if _, err := os.Stat(globalPath); err != nil {
		t.Fatalf("expected global config to be created: %v", err)
	}

	data, err := os.ReadFile(globalPath)
	if err != nil {
		t.Fatalf("read global config: %v", err)
	}
	content := string(data)
	for _, needle := range []string{
		"apiVersion: agent-marketplace/v4",
		"harnesses:",
	} {
		if !strings.Contains(content, needle) {
			t.Fatalf("expected skeleton to contain %q, got:\n%s", needle, content)
		}
	}
	if _, err := LoadV4ConfigFromPath(globalPath); err != nil {
		t.Fatalf("generated skeleton is not a valid v4 config: %v\n%s", err, content)
	}
	// Logging is intentionally omitted from the skeleton; the runtime falls
	// back to code defaults unless the user opts in.
	if strings.Contains(content, "logging:") {
		t.Fatalf("skeleton must not contain a logging block, got:\n%s", content)
	}

	// Second call should be a no-op and not error.
	if err := EnsureGlobalConfig(); err != nil {
		t.Fatalf("EnsureGlobalConfig second call: %v", err)
	}

	info, err := os.Stat(globalPath)
	if err != nil {
		t.Fatalf("stat global config after second call: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("expected global config to remain non-empty")
	}
}
