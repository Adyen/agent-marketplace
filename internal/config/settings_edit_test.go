package config

import (
	"os"
	"strings"
	"testing"
)

// spec: gui-configuration/editing-a-section-keeps-comments-and-unrelated-keys
func TestSetUserSettingsPreservesCommentsAndUnrelatedKeys(t *testing.T) {
	path := setupUserConfig(t)
	writeTestFile(t, path, []byte("apiVersion: agent-marketplace/v4\n# keep me\nharnesses:\n  - factory\n"))

	if err := SetUserSettings(path, "backup", map[string]any{"max_days": 7}); err != nil {
		t.Fatalf("SetUserSettings: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, want := range []string{"# keep me", "harnesses:", "backup:", "max_days: 7"} {
		if !strings.Contains(content, want) {
			t.Fatalf("expected %q in:\n%s", want, content)
		}
	}
}

// spec: gui-configuration/clearing-the-last-key-removes-the-section
func TestSetUserSettingsClearingRemovesKeyAndEmptySection(t *testing.T) {
	path := setupUserConfig(t)
	if err := SetUserSettings(path, "logging", map[string]any{"level": "warn"}); err != nil {
		t.Fatalf("set logging level: %v", err)
	}
	if err := SetUserSettings(path, "logging", map[string]any{"level": nil}); err != nil {
		t.Fatalf("clear logging level: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "logging:") {
		t.Fatalf("expected empty logging section removed, got:\n%s", data)
	}
}
