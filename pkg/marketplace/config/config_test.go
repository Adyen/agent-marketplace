package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// spec: marketplace-admin-auth/unsafe-browser-bases-fail-during-configuration-loading
// spec: marketplace-admin-auth/unsupported-encoded-browser-bases-fail-during-configuration-loading
func TestLoadConfigRejectsUnsafeBrowserBase(t *testing.T) {
	for _, raw := range []string{
		"https://user:browser-secret@example.com",
		"https://marketplace.example/browser#fragment",
		"https://marketplace.example/browser?oauth_token=browser-secret",
		"https://marketplace.example/browser?view=compact",
		"https://marketplace.example//",
		"https://marketplace.example//admin",
		"https://marketplace.example/tools//admin",
		"https://marketplace.example/./admin",
		"https://marketplace.example/%2e/admin",
		"https://marketplace.example/tools/%2e%2e/admin",
		"https://marketplace.example/%5cadmin",
		"https://marketplace.example/%0aadmin",
		"https://marketplace.example/%C2%85admin",
		"https://marketplace.example/tools%2F",
		"https://marketplace.example/my%20market",
		"https://marketplace.example/t%C3%A9st",
		"https://marketplace.example/%61dmin",
		"https://marketplace.example/my%25market",
		"https://marketplace.example/my market",
		"https://marketplace.example/tést",
	} {
		t.Run(raw, func(t *testing.T) {
			yaml := strings.Replace(validConfigYAML(), "canonical_url: https://marketplace.test", "canonical_url: https://marketplace.test\n  browser_base: "+raw, 1)
			_, err := LoadConfig(writeConfig(t, yaml))
			if err == nil || !strings.Contains(err.Error(), "instance.browser_base") || strings.Contains(err.Error(), "browser-secret") {
				t.Fatalf("LoadConfig browser base %q error = %v", raw, err)
			}
		})
	}
}

func writeConfig(t *testing.T, yaml string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func validConfigYAML() string {
	return configYAML(registryYAML(""))
}

func configYAML(registriesBlock string) string {
	return `apiVersion: agent-marketplace.io/marketplace/v1
instance:
  id: test-mp
  name: Test Marketplace
  canonical_url: https://marketplace.test
listen: 127.0.0.1:8080
storage:
  metadata:
    driver: sqlite
    dsn: /tmp/marketplace.db
  blobs:
    driver: filesystem
    path: /tmp/blobs
acquisition_default: mirror
refresh:
  interval: 30m
policy:
  hidden_content: reject
  license_allowlist:
    - MIT
    - Apache-2.0
    - BSD-2-Clause
    - BSD-3-Clause
  limits:
    repository_bytes: 104857600
    file_count: 1024
    file_bytes: 2097152
    artifact_bytes: 16777216
    clone_duration: 300s
    ingestion_duration: 120s
registries:
` + registriesBlock + `revocations:
  registry_ids: []
  coordinates: []
  revisions: []
`
}

func registryYAML(extra string) string {
	return `  - id: src-test
    slug: example-source
    aliases: []
    origin: https://github.com/example/resources.git
    ref: main
    acquisition: mirror
    publisher:
      name: Example
    license: MIT
    roots:
      - path: .agents
        source_harness: factory
` + extra
}
