package config

import (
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
