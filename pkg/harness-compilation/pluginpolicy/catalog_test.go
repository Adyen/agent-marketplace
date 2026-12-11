package pluginpolicy

import (
	"strings"
	"testing"
	"testing/fstest"
)

const validFormat = `schema: 1
format: claude-plugin
role: package
evidence:
  checked: "2026-10-15"
  refs: [synthetic-test-fixture]
versions: []
manifest:
  fields:
    name: {required: true, type: string, invalid: refuse-package}
components:
  skills: immediate-children
dependencies: refuse-package
`

var validAgentFormat = strings.Replace(validFormat,
	"format: claude-plugin", "format: agent-plugin", 1)

const validCatalogFormat = `schema: 1
format: agent-marketplace
role: catalog
evidence:
  checked: "2026-10-15"
  refs: [synthetic-test-fixture]
versions: []
manifest:
  fields:
    name: {required: true, type: string, invalid: refuse-package}
components:
  skills: immediate-children
catalog:
  sources:
    path: acquire
dependencies: refuse-package
`

const validHarness = `schema: 1
harness: devin
evidence:
  checked: "2026-10-15"
  refs: [synthetic-test-fixture]
accepts: [claude-plugin]
delivery:
  decompose: {status: verified}
  native: {status: unverified}
`

func loadAll(t *testing.T, format, harness string, probes []string) error {
	formats := map[string]string{}
	if format != "" {
		formats["claude-plugin"] = format
	}
	return loadAllFormats(t, formats, harness, probes)
}

func loadAllFormats(t *testing.T, formats map[string]string, harness string, probes []string) error {
	t.Helper()
	files := fstest.MapFS{}
	for name, data := range formats {
		files["formats/"+name+".yaml"] = &fstest.MapFile{Data: []byte(data)}
	}
	if harness != "" {
		files["catalogs/devin.yaml"] = &fstest.MapFile{Data: []byte(harness)}
	}
	_, err := loadCatalogs(files, "formats/*.yaml", "catalogs/*.yaml", probes)
	return err
}

// spec: plugin-policy-catalogs/a-scope-declared-verified-without-a-probe-fails-the-check
func TestNativeDeliveryVerifiedScopeRequiresProbe(t *testing.T) {
	harness := strings.Replace(validHarness, "native: {status: unverified}", `native:
    user: {status: verified, format: claude-plugin}
    repo: {status: unverified}`, 1)
	err := loadAll(t, validFormat, harness, []string{ClaudeNativePluginProbeID})
	if err == nil || !strings.Contains(err.Error(), "delivery.native.user.probe") {
		t.Fatalf("catalog error = %v, want delivery.native.user.probe", err)
	}
}

// spec: plugin-policy-catalogs/malformed-plugin-catalogs-fail-the-check
func TestMalformedCatalogsRejected(t *testing.T) {
	for _, tc := range []struct {
		name    string
		format  string
		harness string
		want    string
	}{
		{
			name:    "unknown key in format catalog",
			format:  strings.Replace(validFormat, "versions: []", "bogus_field: 1\nversions: []", 1),
			harness: validHarness,
			want:    "bogus_field",
		},
		{
			name:    "duplicate key in format catalog",
			format:  strings.Replace(validFormat, "schema: 1", "schema: 1\nschema: 1", 1),
			harness: validHarness,
			want:    "duplicate",
		},
		{
			name:    "field outcome outside the allowed set",
			format:  strings.Replace(validFormat, "invalid: refuse-package", "invalid: shred-package", 1),
			harness: validHarness,
			want:    "shred-package",
		},
		{
			name:    "blocking outcome without a diagnostic code",
			harness: strings.Replace(validHarness, "delivery:", "surfaces:\n  plugin:\n    skill:\n      permissions: {block-member: true}\ndelivery:", 1),
			format:  validFormat,
			want:    "block-member",
		},
		{
			name: "unknown policy reference",
			format: strings.Replace(strings.Replace(validFormat,
				"role: package", "role: catalog", 1),
				"dependencies: refuse-package", "catalog:\n  entry_overlay: entry-overlay.bogus\n  sources:\n    path: acquire\ndependencies: refuse-package", 1),
			harness: validHarness,
			want:    "entry-overlay.bogus",
		},
		{
			name:    "unknown format reference in accepts",
			format:  validFormat,
			harness: strings.Replace(validHarness, "accepts: [claude-plugin]", "accepts: [bogus-plugin]", 1),
			want:    "bogus-plugin",
		},
		{
			name:    "missing evidence refs",
			format:  strings.Replace(validFormat, "  refs: [synthetic-test-fixture]\n", "", 1),
			harness: validHarness,
			want:    "evidence",
		},
		{
			name:    "catalog role without catalog block",
			format:  strings.Replace(validFormat, "role: package", "role: catalog", 1),
			harness: validHarness,
			want:    "catalog",
		},
		{
			name:    "unknown component discovery rule",
			format:  strings.Replace(validFormat, "skills: immediate-children", "skills: recursively", 1),
			harness: validHarness,
			want:    "recursively",
		},
		{
			name:    "dependencies outcome outside refuse-package",
			format:  strings.Replace(validFormat, "dependencies: refuse-package", "dependencies: install", 1),
			harness: validHarness,
			want:    "dependencies",
		},
		{
			name:    "unknown surface outcome",
			format:  validFormat,
			harness: strings.Replace(validHarness, "delivery:", "surfaces:\n  plugin:\n    skill:\n      name: erase\ndelivery:", 1),
			want:    "erase",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := loadAll(t, tc.format, tc.harness, nil)
			if err == nil {
				t.Fatalf("invalid catalog accepted; want failure containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want mention of %q", err, tc.want)
			}
		})
	}
}

// spec: plugin-policy-catalogs/verified-native-delivery-for-an-unaccepted-format-fails-the-check
func TestVerifiedNativeDeliveryForUnacceptedFormatFails(t *testing.T) {
	native := func(format string) string {
		return strings.Replace(validHarness,
			"native: {status: unverified}",
			"native: {status: verified, format: "+format+", probe: probe-x}", 1)
	}
	for _, tc := range []struct {
		name    string
		formats map[string]string
		format  string
	}{
		{
			name:    "package format outside accepts",
			formats: map[string]string{"claude-plugin": validFormat, "agent-plugin": validAgentFormat},
			format:  "agent-plugin",
		},
		{
			name:    "catalog-role format",
			formats: map[string]string{"claude-plugin": validFormat, "agent-marketplace": validCatalogFormat},
			format:  "agent-marketplace",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := loadAllFormats(t, tc.formats, native(tc.format), []string{"probe-x"})
			if err == nil || !strings.Contains(err.Error(), "does not accept") {
				t.Fatalf("error = %v, want a does-not-accept failure", err)
			}
			if !strings.Contains(err.Error(), tc.format) {
				t.Fatalf("error = %v, want mention of %q", err, tc.format)
			}
		})
	}
}
