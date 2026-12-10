package config

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// spec: consumer-config-format/writable-layer-version-refusals-name-the-older-migrator
// spec: consumer-config-format/organization-version-refusals-direct-users-to-their-administrator
// spec: consumer-config-format/other-diagnostics-keep-their-existing-guidance
func TestV4VersionRefusalRemediationUsesOwningLayer(t *testing.T) {
	for _, tc := range []struct {
		name, scope string
		source      Source
		admin       bool
	}{
		{name: "user", scope: "user", source: UserPersonal},
		{name: "repo", scope: "repo", source: RepoCommitted},
		{name: "local", scope: "local", source: RepoPersonal},
		{name: "organization", source: Organization, admin: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			root := filepath.Join(dir, "config.yaml")
			writeIncludeConfig(t, root, "sources: {}\n")
			_, err := LoadV4ConfigIfPresent(root, tc.source)
			assertV4Remediation(t, err, tc.scope, tc.admin, "v4.api-version-required")

			fragment := filepath.Join(dir, "fragment.yaml")
			writeIncludeConfig(t, root, "apiVersion: agent-marketplace/v4\ninclude: [fragment.yaml]\n")
			writeIncludeConfig(t, fragment, "apiVersion: agent-marketplace/v2\n")
			_, err = LoadV4ConfigIfPresent(root, tc.source)
			assertV4Remediation(t, err, tc.scope, tc.admin, "v4.api-version")
		})
	}
}

// spec: command-error-output/validation-errors-name-the-authored-file
func TestV4ValidationErrorNamesAuthoredFileAndLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".agents", "config.yaml")
	_, err := ParseV4Config([]byte("apiVersion: agent-marketplace/v4\nsources:\n  bad name: {directory: ./registry}\n"), path, true)
	var validation *V4ValidationError
	if !errors.As(err, &validation) || validation.Code != "v4.source-name" {
		t.Fatalf("error = %v, want v4.source-name validation error", err)
	}
	want := "v4.source-name: " + path + ":3:"
	if !strings.HasPrefix(validation.Error(), want) {
		t.Fatalf("validation message = %q, want prefix %q", validation, want)
	}
}

func assertV4Remediation(t *testing.T, err error, scope string, admin bool, code string) {
	t.Helper()
	var validation *V4ValidationError
	if !errors.As(err, &validation) || validation.Code != code {
		t.Fatalf("error = %v, want %s", err, code)
	}
	remediation, ok := any(validation).(interface{ Remediation() string })
	if !ok {
		t.Fatalf("%s does not expose Remediation()", code)
	}
	hint := remediation.Remediation()
	required := []string{"https://github.com/Adyen/agent-marketplace/blob/main/site/docs/how-to/migrate-configuration.md"}
	if admin {
		required = append(required, "Ask your administrator", "convert and deploy")
	} else {
		required = append(required, "agent-marketplace v4.1.4", "older released migrator", "with that older binary",
			"agent-marketplace migrate --to v4 --scope "+scope+" --dry-run", "include trees or unrepresentable input")
	}
	for _, want := range required {
		if !strings.Contains(hint, want) {
			t.Fatalf("%s remediation lacks %q: %s", code, want, hint)
		}
	}
	lower := strings.ToLower(hint)
	if strings.Contains(lower, "add apiversion") || strings.Contains(lower, "change apiversion") {
		t.Fatalf("%s remediation advises merely editing apiVersion: %s", code, hint)
	}
	if strings.Contains(hint, "agent-marketplace migrate") == admin {
		t.Fatalf("remediation has the wrong migration-command guidance: %s", hint)
	}
}

// spec: resource-selection/required-policy-alone-selects-no-resources
func TestV4RequiredOnlyDoesNotAutoSelectCatalog(t *testing.T) {
	v4, err := ParseV4([]byte(`apiVersion: agent-marketplace/v4
sources: {shared: {git: https://example.test/agents.git, ref: main}}
resources: {shared: {required: true}}
`))
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := v4.ToLegacyConfig(repoLayer)
	if err != nil {
		t.Fatal(err)
	}
	entry := legacy.Registries[0]
	if entry.Required || entry.Default || len(entry.V4Decisions) != 0 {
		t.Fatalf("required-only adapter = %#v", entry)
	}
	if len(entry.Skills.Include) != 0 && entry.Skills.Include != nil {
		t.Fatalf("unexpected selected skills: %#v", entry.Skills.Include)
	}
}

// spec: upgrade-notice/repository-configuration-cannot-set-the-release-check
func TestV4RepositoryLayersRejectUpdateCheck(t *testing.T) {
	v4, err := ParseV4([]byte("apiVersion: agent-marketplace/v4\nupdate_check: {enabled: false}\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []layerKind{repoLayer, localLayer} {
		_, err = v4.ToLegacyConfig(kind)
		var validation *V4ValidationError
		if !errors.As(err, &validation) || validation.Code != "v4.layer-field" || validation.Path != "update_check" {
			t.Fatalf("layer %v: error = %v, want v4.layer-field for update_check", kind, err)
		}
	}
}
