package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTargetApproveUsesDirectPlacePackages(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	for _, sourceKind := range []string{"directory", "git"} {
		t.Run(sourceKind, func(t *testing.T) {
			home := setupTelemetryHome(t)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			root := filepath.Join(home, ".config", "herdr-app")
			state := filepath.Join(home, ".local", "state", "agent-marketplace")
			for _, dir := range []string{root, state} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			binDir := filepath.Join(home, "bin")
			if err := os.MkdirAll(binDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(binDir, "herdr-app"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
			source := filepath.Join(home, "place-source")
			writeDirectPlaceSourceFile(t, source, "resources/herdr-app/mod/night-light/agent-marketplace.yaml", `adapter_id: herdr-app
kind: herdr-app/mod
name: night-light
files:
  - source_path: guide.md
    destination_path: mods/night-light/guide.md
`)
			writeDirectPlaceSourceFile(t, source, "resources/herdr-app/mod/night-light/payload/guide.md", "night light\n")
			if sourceKind == "git" {
				for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE"} {
					t.Setenv(key, "")
					if err := os.Unsetenv(key); err != nil {
						t.Fatalf("unset %s for Git fixture: %v", key, err)
					}
				}
				runGit(t, source, "init", "--object-format=sha1", "--initial-branch=main")
				runGit(t, source, "add", ".")
				runGit(t, source, "-c", "user.name=Agent Marketplace", "-c", "user.email=tests@example.invalid", "commit", "-m", "seed place package")
			}
			sourceDecl := fmt.Sprintf("directory: %q", source)
			if sourceKind == "git" {
				sourceURL := (&url.URL{Scheme: "file", Path: source}).String()
				sourceDecl = fmt.Sprintf("git: %q, ref: main", sourceURL)
			}
			configPath := filepath.Join(home, ".agents", "config.yaml")
			content := fmt.Sprintf(`apiVersion: agent-marketplace/v4
targets: [herdr-app]
sources:
  direct: {%s}
resources:
  direct: [herdr-app.mod/night-light]
`, sourceDecl)
			if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if sourceKind == "git" {
				if output, err := executeCommand("lock", "--scope", "user"); err != nil {
					t.Fatalf("lock direct Git source: %v\n%s", err, output)
				}
			}
			output, err := executeCommandAtTerminal(t, "yes\n", "adapter", "trust", "herdr-app")
			if err != nil {
				t.Fatalf("approve selected direct-source package profile: %v\n%s", err, output)
			}
			if output == "" {
				t.Fatal("target approve produced no result")
			}
		})
	}
}

// spec: target-profile-place/update-syncs-enabled-trusted-adapters-without-unknown-selection-warnings
func TestUpdateSyncsDirectPlacePackagesWithoutUnknownWarnings(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := setupTelemetryHome(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	root := filepath.Join(home, ".config", "herdr-app")
	state := filepath.Join(home, ".local", "state", "agent-marketplace")
	for _, dir := range []string{root, state} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	binDir := filepath.Join(home, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "herdr-app"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	placeOnly := filepath.Join(home, "place-only")
	writeDirectPlaceSourceFile(t, placeOnly, "resources/herdr-app/mod/night-light/agent-marketplace.yaml", `adapter_id: herdr-app
kind: herdr-app/mod
name: night-light
files:
  - source_path: guide.md
    destination_path: mods/night-light/guide.md
`)
	writeDirectPlaceSourceFile(t, placeOnly, "resources/herdr-app/mod/night-light/payload/guide.md", "night light\n")

	mixed := filepath.Join(home, "mixed-source")
	writeDirectPlaceSourceFile(t, mixed, "skills/helper/SKILL.md", "---\nname: helper\ndescription: Helper skill\n---\nBody\n")
	writeDirectPlaceSourceFile(t, mixed, "resources/herdr-app/mod/day-light/agent-marketplace.yaml", `adapter_id: herdr-app
kind: herdr-app/mod
name: day-light
files:
  - source_path: guide.md
    destination_path: mods/day-light/guide.md
`)
	writeDirectPlaceSourceFile(t, mixed, "resources/herdr-app/mod/day-light/payload/guide.md", "day light\n")

	configPath := filepath.Join(home, ".agents", "config.yaml")
	content := fmt.Sprintf(`apiVersion: agent-marketplace/v4
harnesses: [factory, herdr-app]
sources:
  place-only: {directory: %q}
  mixed: {directory: %q}
resources:
  place-only: [herdr-app.mod/night-light]
  mixed: [skill/helper, herdr-app.mod/day-light]
`, placeOnly, mixed)
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, err := executeCommandAtTerminal(t, "yes\n", "adapter", "trust", "herdr-app"); err != nil {
		t.Fatalf("adapter trust herdr-app: %v\n%s", err, output)
	}

	dryOut, err := executeCommand("update", "--dry-run")
	if err != nil {
		t.Fatalf("update --dry-run: %v\n%s", err, dryOut)
	}
	if strings.Contains(dryOut, "was selected but not found") || strings.Contains(dryOut, "unknown ") {
		t.Fatalf("update --dry-run reported spurious unknown selection warning:\n%s", dryOut)
	}

	updateOut, err := executeCommand("update")
	if err != nil {
		t.Fatalf("update: %v\n%s", err, updateOut)
	}
	if strings.Contains(updateOut, "was selected but not found") || strings.Contains(updateOut, "unknown ") {
		t.Fatalf("update reported spurious unknown selection warning:\n%s", updateOut)
	}
	for _, want := range []struct {
		rel  string
		body string
	}{
		{rel: filepath.Join("mods", "night-light", "guide.md"), body: "night light\n"},
		{rel: filepath.Join("mods", "day-light", "guide.md"), body: "day light\n"},
	} {
		data, err := os.ReadFile(filepath.Join(root, want.rel))
		if err != nil {
			t.Fatalf("update did not materialize %s: %v\noutput:\n%s", want.rel, err, updateOut)
		}
		if string(data) != want.body {
			t.Fatalf("%s = %q, want %q", want.rel, data, want.body)
		}
	}
}

func writeDirectPlaceSourceFile(t *testing.T, root, relative, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
