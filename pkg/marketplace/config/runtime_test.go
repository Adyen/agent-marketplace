package config

import (
	"strings"
	"testing"
)

// spec: marketplace-runtime-configuration/the-indexing-generation-excludes-secret-values
func TestParseConfigAndIndexingGenerationCanonicalProjection(t *testing.T) {
	original, err := ParseConfig([]byte(validConfigYAML()))
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}

	reformatted := strings.Replace(validConfigYAML(), "apiVersion:", "# operator note\napiVersion:", 1)
	registry := `  - id: src-test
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
`
	reorderedRegistry := `  - origin: https://github.com/example/resources.git
    ref: main
    slug: example-source
    aliases: []
    id: src-test
    publisher:
      name: Example
    license: MIT
    roots:
      - source_harness: factory
        path: .agents
`
	if !strings.Contains(reformatted, registry) {
		t.Fatal("valid config fixture no longer contains the registry block")
	}
	reformatted = strings.Replace(reformatted, registry, reorderedRegistry, 1)
	alternate, err := ParseConfig([]byte(reformatted))
	if err != nil {
		t.Fatalf("ParseConfig reformatted candidate: %v", err)
	}
	want := "semantic-v1:567c212d449a2656f9bd5f3c1840d3b42cb4c18696833078c18422051c8b6537"
	got, err := IndexingGeneration(original, original.Registries[0])
	if err != nil {
		t.Fatalf("IndexingGeneration: %v", err)
	}
	if got != want {
		t.Fatalf("IndexingGeneration = %q, want independently authored %q", got, want)
	}
	alternateGeneration, err := IndexingGeneration(alternate, alternate.Registries[0])
	if err != nil {
		t.Fatalf("IndexingGeneration alternate: %v", err)
	}
	if alternateGeneration != got {
		t.Fatalf("reformatted/default-equivalent generation = %q, want %q", alternateGeneration, got)
	}

	withSecretsA := parseRuntimeConfig(t)
	withSecretsA.Registries[0].Credentials = Credentials{
		SSHKey: &SSHKeyCredential{File: "/keys/deploy", Value: "ssh-secret-one"},
		Token:  &TokenCredential{Env: "MARKETPLACE_TOKEN", Value: "token-secret-one"},
	}
	withSecretsB := parseRuntimeConfig(t)
	withSecretsB.Registries[0].Credentials = Credentials{
		SSHKey: &SSHKeyCredential{File: "/keys/deploy", Value: "ssh-secret-two"},
		Token:  &TokenCredential{Env: "MARKETPLACE_TOKEN", Value: "token-secret-two"},
	}
	secretGenerationA, err := IndexingGeneration(withSecretsA, withSecretsA.Registries[0])
	if err != nil {
		t.Fatalf("IndexingGeneration with first secrets: %v", err)
	}
	secretGenerationB, err := IndexingGeneration(withSecretsB, withSecretsB.Registries[0])
	if err != nil {
		t.Fatalf("IndexingGeneration with second secrets: %v", err)
	}
	if secretGenerationA != secretGenerationB {
		t.Fatalf("secret-value-only change altered generation: %q != %q", secretGenerationA, secretGenerationB)
	}
}

// spec: marketplace-runtime-configuration/a-comment-and-formatting-edit-causes-no-registry-work
func TestClassifySpelledOutEmptyCollectionsChangeNothing(t *testing.T) {
	omitted := strings.Replace(validConfigYAML(), "    aliases: []\n", "", 1)
	omitted = strings.Replace(omitted, "revocations:\n  registry_ids: []\n  coordinates: []\n  revisions: []\n", "", 1)
	base, err := ParseConfig([]byte(omitted))
	if err != nil {
		t.Fatalf("ParseConfig omitted collections: %v", err)
	}
	spelled, err := ParseConfig([]byte(validConfigYAML() + "installation_metrics:\n  labels: {}\n"))
	if err != nil {
		t.Fatalf("ParseConfig spelled-out collections: %v", err)
	}

	for _, pair := range [][2]Config{{base, spelled}, {spelled, base}} {
		got, err := Classify(pair[0], pair[0], pair[1])
		if err != nil {
			t.Fatalf("Classify: %v", err)
		}
		if len(got.MetadataChanged)+len(got.IndexingChanged)+len(got.RestartRequired)+len(got.Added)+len(got.Removed) != 0 || got.RefreshIntervalChanged {
			t.Fatalf("spelled-out empty collections classification = %+v", got)
		}
	}
}

func parseRuntimeConfig(t *testing.T) Config {
	t.Helper()
	cfg, err := ParseConfig([]byte(validConfigYAML()))
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	return cfg
}
