package config

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// spec: consumer-config-format/unsupported-direct-selector-combination
func TestV4NativeSelectorConflicts(t *testing.T) {
	for _, source := range []string{
		"marketplace: https://market.example",
		"directory: ./source, source_harness: claude",
		"directory: ./source, format: example",
	} {
		t.Run(source, func(t *testing.T) {
			_, err := ParseV4([]byte("apiVersion: agent-marketplace/v4\nsources: {m: {" + source + ", source_adapter: herdr-app}}\n"))
			if err == nil || !strings.Contains(err.Error(), "source_adapter") || strings.Contains(err.Error(), "v4.unknown-field") {
				t.Fatalf("want native selector combination refusal, got %v", err)
			}
		})
	}
}

func TestV4NativeIncludedSourceConflict(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "config.yaml")
	v4OnlyWriteFixture(t, root, "apiVersion: agent-marketplace/v4\ninclude: fragment.yaml\nsources: {m: {directory: ./source, source_adapter: invented-app}}\n")
	v4OnlyWriteFixture(t, filepath.Join(dir, "fragment.yaml"), "sources: {m: {directory: ./source, source_adapter: another-app}}\n")
	_, err := LoadV4ConfigFromPath(root)
	var validation *V4ValidationError
	if !errors.As(err, &validation) || validation.Code != "v4.source-conflict" || validation.Path != "sources.m" {
		t.Fatalf("want conflicting native source diagnostic, got %v", err)
	}
}
