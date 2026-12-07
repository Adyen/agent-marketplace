package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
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
