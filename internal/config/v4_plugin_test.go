package config

import (
	"errors"
	"strings"
	"testing"
)

func v4Code(t *testing.T, err error, code string) {
	t.Helper()
	var validation *V4ValidationError
	if !errors.As(err, &validation) || validation.Code != code {
		t.Fatalf("error = %v, want code %s", err, code)
	}
}

func v4PluginConfig(body string) []byte {
	return []byte(`apiVersion: agent-marketplace/v4
sources:
  team-plugins:
    directory: ./plugins
    format: claude-marketplace
resources:
` + body)
}

// spec: plugin-packages/format-on-a-marketplace-source-is-refused
func TestV4FormatOnMarketplaceSourceRefused(t *testing.T) {
	_, err := ParseV4Config([]byte(`apiVersion: agent-marketplace/v4
sources:
  cloud:
    marketplace: https://market.example/api
    format: claude-marketplace
`), "/repo/.agents/config.yaml", true)
	v4Code(t, err, "v4.option-combination")
}

// spec: plugin-packages/format-combined-with-source-harness-is-refused
func TestV4FormatWithSourceHarnessRefused(t *testing.T) {
	_, err := ParseV4Config([]byte(`apiVersion: agent-marketplace/v4
sources:
  team:
    git: https://git.example/team.git
    ref: main
    source_harness: claude
    format: claude-marketplace
`), "/repo/.agents/config.yaml", true)
	v4Code(t, err, "v4.option-combination")
}

// spec: plugin-packages/unknown-format-is-refused
func TestV4UnknownFormatRefused(t *testing.T) {
	_, err := ParseV4Config([]byte(`apiVersion: agent-marketplace/v4
sources:
  team:
    directory: ./plugins
    format: made-up-format
`), "/repo/.agents/config.yaml", true)
	var validation *V4ValidationError
	if !errors.As(err, &validation) || validation.Code != "plugin.format.unknown" {
		t.Fatalf("error = %v, want plugin.format.unknown", err)
	}
	if !strings.Contains(validation.Path, "sources.team.format") {
		t.Fatalf("error path = %q, want sources.team.format", validation.Path)
	}
}

// spec: plugin-packages/plugin-options-are-refused-on-other-kinds
func TestV4PluginOptionsRefusedOnOtherKinds(t *testing.T) {
	for _, body := range []string{
		`  team-plugins: [skill/review: {delivery: decompose}]`,
		`  team-plugins: [skill/review: {exclude: [command/legacy]}]`,
		`  team-plugins: [collection/bundle: {delivery: native}]`,
		`  team-plugins: [collection/bundle: {exclude: [skill/x]}]`,
	} {
		_, err := ParseV4Config(v4PluginConfig(body), "/repo/.agents/config.yaml", true)
		v4Code(t, err, "v4.option-combination")
	}
}

// spec: plugin-packages/installed-name-alias-on-a-plugin-is-refused
func TestV4InstalledNameAliasOnPluginRefused(t *testing.T) {
	_, err := ParseV4Config(v4PluginConfig(`  team-plugins: [plugin/review-kit: {as: other-name}]`), "/repo/.agents/config.yaml", true)
	v4Code(t, err, "v4.option-combination")
}
