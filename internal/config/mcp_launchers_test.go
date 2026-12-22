package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const v4Header = "apiVersion: agent-marketplace/v4\n"

func writeLauncherConfig(t *testing.T, root, fragment string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if fragment != "" {
		root = "include: fragment.yaml\n" + root
		if err := os.WriteFile(filepath.Join(dir, "fragment.yaml"), []byte(fragment), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, []byte(v4Header+root), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func requireLauncherError(t *testing.T, err error, code string) {
	t.Helper()
	var validation *V4ValidationError
	if !errors.As(err, &validation) || validation.Code != code || !strings.HasPrefix(validation.Path, "mcp_launchers") {
		t.Fatalf("error = %v, want %s for mcp_launchers", err, code)
	}
}

// spec: mcp-launchers/launcher-entries-are-accepted-from-the-organization-file-and-its-includes
func TestMcpLaunchersMergeIncludes(t *testing.T) {
	path := writeLauncherConfig(t,
		"mcp_launchers: [{origin: 'https://two.example:8443', command: launch-two}]\n",
		"mcp_launchers: [{origin: 'https://one.example', command: /opt/bin/launch-one}]\n")
	loaded, err := LoadV4ConfigFromPath(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := loaded.ToLegacyConfig(organizationLayer)
	if err != nil {
		t.Fatal(err)
	}
	want := []McpLauncher{
		{Origin: "https://one.example", Command: "/opt/bin/launch-one"},
		{Origin: "https://two.example:8443", Command: "launch-two"},
	}
	if !reflect.DeepEqual(cfg.McpLaunchers, want) {
		t.Fatalf("launchers = %#v, want %#v", cfg.McpLaunchers, want)
	}
}

// spec: mcp-launchers/invalid-launcher-entries-are-refused
func TestMcpLaunchersRejectInvalidEntries(t *testing.T) {
	entries := map[string]string{
		"missing origin":         "{command: launch}",
		"http origin":            "{origin: 'http://one.example', command: launch}",
		"origin without host":    "{origin: 'https://', command: launch}",
		"origin with slash":      "{origin: 'https://one.example/', command: launch}",
		"origin with path":       "{origin: 'https://one.example/mcp', command: launch}",
		"origin with query":      "{origin: 'https://one.example?x=1', command: launch}",
		"origin with bare query": "{origin: 'https://one.example?', command: launch}",
		"origin with fragment":   "{origin: 'https://one.example#x', command: launch}",
		"origin with userinfo":   "{origin: 'https://user@one.example', command: launch}",
		"origin with empty port": "{origin: 'https://one.example:', command: launch}",
		"port out of range":      "{origin: 'https://one.example:65536', command: launch}",
		"interpolated origin":    "{origin: 'https://$HOST', command: launch}",
		"padded origin":          "{origin: ' https://one.example', command: launch}",
		"missing command":        "{origin: 'https://one.example'}",
		"boolean command":        "{origin: 'https://one.example', command: false}",
		"blank command":          "{origin: 'https://one.example', command: ' '}",
		"command with arguments": "{origin: 'https://one.example', command: 'launch --now'}",
		"command with newline":   `{origin: 'https://one.example', command: "launch\n"}`,
		"interpolated command":   "{origin: 'https://one.example', command: '${BIN}/launch'}",
		"bare variable command":  "{origin: 'https://one.example', command: '$BIN'}",
		"opencode reference":     "{origin: 'https://one.example', command: '{env:BIN}'}",
		"unknown field":          "{origin: 'https://one.example', command: launch, args: [x]}",
		"null entry":             "null",
	}
	for name, entry := range entries {
		t.Run(name, func(t *testing.T) {
			_, err := ParseV4Config([]byte(v4Header+"mcp_launchers: ["+entry+"]\n"), "config.yaml", true)
			requireLauncherError(t, err, "v4.auxiliary")
		})
	}
	_, err := ParseV4Config([]byte(v4Header+"mcp_launchers: {origin: 'https://one.example', command: launch}\n"), "config.yaml", true)
	requireLauncherError(t, err, "v4.auxiliary")
}

// spec: mcp-launchers/duplicate-launcher-origins-are-refused
func TestMcpLaunchersRejectDuplicateOrigins(t *testing.T) {
	const first = "{origin: 'https://one.example', command: first}"
	for name, second := range map[string]string{
		"same":         "{origin: 'https://one.example', command: second}",
		"letter case":  "{origin: 'https://ONE.example', command: second}",
		"default port": "{origin: 'https://one.example:443', command: second}",
		"padded port":  "{origin: 'https://one.example:0443', command: second}",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseV4Config([]byte(v4Header+"mcp_launchers: ["+first+", "+second+"]\n"), "config.yaml", true)
			requireLauncherError(t, err, "v4.auxiliary")
			_, err = LoadV4ConfigFromPath(writeLauncherConfig(t, "mcp_launchers: ["+first+"]\n", "mcp_launchers: ["+second+"]\n"))
			requireLauncherError(t, err, "v4.auxiliary")
		})
	}
}

// spec: mcp-launchers/launcher-policy-is-refused-outside-the-organization-layer
func TestMcpLaunchersRefusedOutsideOrganization(t *testing.T) {
	for name, source := range map[string]Source{"user": UserPersonal, "repository": RepoCommitted, "personal-local": RepoPersonal} {
		for _, value := range []string{"[{origin: 'https://one.example', command: launch}]", "[]", "null", ""} {
			t.Run(name+"/"+value, func(t *testing.T) {
				key := "mcp_launchers: " + value + "\n"
				for _, path := range []string{writeLauncherConfig(t, key, ""), writeLauncherConfig(t, "", key)} {
					_, err := LoadV4ConfigIfPresent(path, source)
					requireLauncherError(t, err, "v4.layer-field")
				}
			})
		}
	}
}
