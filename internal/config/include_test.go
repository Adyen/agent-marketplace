package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeIncludeConfig(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// spec: consumer-config-format/versionless-roots-are-refused-in-every-consumer-layer
// spec: consumer-config-format/v4-fragments-preserve-include-authority
func TestIncludedFragmentMayOmitAPIVersionButRootMayNot(t *testing.T) {
	dir := t.TempDir()
	fragment := filepath.Join(dir, "fragment.yaml")
	root := filepath.Join(dir, "config.yaml")
	for _, version := range []string{"", "apiVersion: agent-marketplace/v4\n"} {
		writeIncludeConfig(t, fragment, version+"sources: {shared: {directory: ./registry}}\nresources: {shared: [skill/review]}\n")
		writeIncludeConfig(t, root, "include: fragment.yaml\n")
		_, err := LoadConfigFromPath(root)
		var validation *V4ValidationError
		if !errors.As(err, &validation) || validation.Code != "v4.api-version-required" || validation.Path != root {
			t.Fatalf("error = %v, want root version refusal", err)
		}
		writeIncludeConfig(t, root, "apiVersion: agent-marketplace/v4\ninclude: fragment.yaml\n")
		cfg, err := LoadConfigFromPath(root)
		if err != nil || cfg == nil || len(cfg.Registries) != 1 || cfg.Registries[0].URL != filepath.Join(canonicalPath(t, dir), "registry") || !reflect.DeepEqual(cfg.Registries[0].Skills.Include, []string{"review"}) {
			t.Fatalf("accepted fragment lost selection/base: cfg=%#v err=%v", cfg, err)
		}
	}
}

// spec: logging/user-logging-settings-include-fragments
func TestUserLoggingLoaderResolvesIncludes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeIncludeConfig(t, filepath.Join(home, ".agents", "logging.yaml"), "logging:\n  level: debug\n")
	writeIncludeConfig(t, filepath.Join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\ninclude: logging.yaml\n")
	logging, err := LoadUserLoggingConfig()
	if err != nil {
		t.Fatal(err)
	}
	if logging == nil || logging.Level == nil || *logging.Level != "debug" {
		t.Fatalf("logging = %#v", logging)
	}
}

// spec: configuration-settings/settings-with-an-unreadable-acquisition-lock
// spec: logging/logging-needs-no-acquisition-lock
func TestLoadUserLoggingConfigIgnoresUnreadableLock(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeIncludeConfig(t, filepath.Join(home, ".agents", "config.yaml"), `apiVersion: agent-marketplace/v4
logging: {level: debug}
sources: {hosted: {marketplace: https://marketplace.invalid}}
`)
	if err := os.MkdirAll(filepath.Join(home, ".agents", "lock.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	logging, err := LoadUserLoggingConfig()
	if err != nil {
		t.Fatalf("LoadUserLoggingConfig: %v", err)
	}
	if logging == nil || logging.Level == nil || *logging.Level != "debug" {
		t.Fatalf("logging = %#v", logging)
	}
}
