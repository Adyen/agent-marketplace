package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
)

const directoryAdapterProfileYAML = `apiVersion: agent-marketplace.io/adapter/v1
id: invented-app
label: Invented App
platforms: [macos, linux]
roots: {user: {override: INVENTED_APP_HOME, default: {macos: {base: home, path: .config/invented-app}, linux: {base: home, path: .config/invented-app}}, allowed_bases: [home]}}
kinds: {mod: {deliver: place, into: [mods/]}}
`

// spec: target-profile-place/adapter-list-includes-configured-directory-and-git-adapters
func TestAdapterListDiscoversDirectoryAdapter(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home, repo, source := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	config.SetTestV3OrganizationConfigPath(t, filepath.Join(home, "no-org.yaml"))
	if err := os.MkdirAll(filepath.Join(source, "adapters"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "adapters", "invented-app.yaml"), []byte(directoryAdapterProfileYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	resourceDir := filepath.Join(source, "resources", "invented-app", "mod", "sample")
	if err := os.MkdirAll(resourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, source, "hello", "Directory adapter sibling", nil)
	writeConfig(t, filepath.Join(home, ".agents/config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [invented-app]\nsources:\n  fixture:\n    directory: "+source+"\nresources:\n  fixture: {include: [adapter/invented-app]}\n")
	writeConfig(t, filepath.Join(repo, ".agents/config.yaml"), "apiVersion: agent-marketplace/v4\n")
	withWorkingDir(t, repo)

	adapterList, err := executeCommand("adapter", "list")
	if err != nil || !strings.Contains(adapterList, "invented-app") {
		t.Fatalf("adapter list = %v\n%s; want directory adapter listed", err, adapterList)
	}
	listOut, err := executeCommand("list")
	if err != nil || !strings.Contains(listOut, "sample") {
		t.Fatalf("list = %v\n%s; want available adapter resource", err, listOut)
	}
}

// spec: target-profile-place/status-default-concise-verbose-json-evidence
func TestStatusVerboseAndJSONFlags(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home, repo, source := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	targetRoot := filepath.Join(home, "invented-app-home")
	if err := os.MkdirAll(targetRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INVENTED_APP_HOME", targetRoot)
	config.SetTestV3OrganizationConfigPath(t, filepath.Join(home, "no-org.yaml"))
	if err := os.MkdirAll(filepath.Join(source, "adapters"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "adapters", "invented-app.yaml"), []byte(directoryAdapterProfileYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	resourceDir := filepath.Join(source, "resources", "invented-app", "mod", "sample")
	if err := os.MkdirAll(resourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, source, "hello", "Directory adapter sibling", nil)
	writeConfig(t, filepath.Join(home, ".agents/config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [invented-app]\nsources:\n  fixture:\n    directory: "+source+"\nresources:\n  fixture: {include: [adapter/invented-app, invented-app.mod/sample]}\n")
	writeConfig(t, filepath.Join(repo, ".agents/config.yaml"), "apiVersion: agent-marketplace/v4\n")
	withWorkingDir(t, repo)

	verbose, err := executeCommand("status", "--verbose")
	if err != nil || !strings.Contains(verbose, "DRIFT") {
		t.Fatalf("status --verbose = %v\n%s; want normal sections", err, verbose)
	}
	jsonOut, err := executeCommand("status", "--json")
	if err != nil {
		t.Fatalf("status --json = %v\n%s", err, jsonOut)
	}
	var decoded struct {
		AdapterResources []struct {
			Adapter string `json:"adapter"`
		} `json:"adapter_resources"`
	}
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil {
		t.Fatalf("status --json is not valid JSON: %v\n%s", err, jsonOut)
	}
}
