package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// spec: hook-sync-diagnostics/marketplace-and-collection-installs-retain-hook-review
func TestMarketplaceInstallsPrintPendingHookReview(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	for _, test := range []struct {
		name    string
		server  func(*testing.T) *httptest.Server
		locator string
	}{
		{"resource", func(t *testing.T) *httptest.Server { return newSelfCanonicalV4MarketplaceServer(t, "mp", "review") }, "/r/tools/skill/review"},
		{"collection", func(t *testing.T) *httptest.Server {
			return newV4MarketplaceCollectionServer(t, "mp", "bundle", "review")
		}, "/r/tools/collection/bundle"},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
			t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
			registry := t.TempDir()
			hookReviewRegistry(t, registry, "echo marketplace-install-review")
			_, native := hookReviewRepo(t, registry)
			server := test.server(t)
			defer server.Close()
			output, err := executeCommand("install", server.URL+test.locator, "--scope", "repo", "--yes")
			if err != nil {
				t.Fatalf("Marketplace %s install: %v\n%s", test.name, err, output)
			}
			for _, want := range []string{"Hook changes:", "echo marketplace-install-review", "materialize.hook.review"} {
				if !strings.Contains(output, want) {
					t.Fatalf("Marketplace %s install lost %q:\n%s", test.name, want, output)
				}
			}
			if hookReviewFileCommand(t, native) != "echo marketplace-install-review" {
				t.Fatal("Marketplace install did not publish the reviewed hook")
			}
		})
	}
}

// spec: hook-sync-diagnostics/partial-mutation-failures-retain-completed-review
func TestMutationFailuresPrintPublishedHookReview(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	for _, command := range []string{"install", "update"} {
		t.Run(command, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
			t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
			registry := t.TempDir()
			hookReviewRegistry(t, registry, "echo partial-review")
			writeFile(t, filepath.Join(registry, ".factory", "droids", "restricted.md"), "---\nname: restricted\ndescription: Read-only fixture\ntools: read-only\n---\nReview.\n")
			repo := t.TempDir()
			configPath := filepath.Join(repo, ".agents", "config.yaml")
			writeConfig(t, configPath, "apiVersion: agent-marketplace/v4\nharnesses: [factory, gemini]\nsources:\n  fixture:\n    directory: "+registry+"\n    source_harness: factory\nresources:\n  fixture: {include: [hook/PreToolUse-command, subagent/restricted]}\n")
			withWorkingDir(t, repo)
			args := []string{command}
			if command == "install" {
				args = append(args, "--all", "--scope", "repo")
			}
			output, err := executeCommand(args...)
			if err == nil || !strings.Contains(err.Error(), "subagent.security-restriction-unsupported") {
				t.Fatalf("%s did not retain the independent materialization failure: %v\n%s", command, err, output)
			}
			for _, want := range []string{"Hook changes:", "echo partial-review", "materialize.hook.review"} {
				if !strings.Contains(output, want) {
					t.Fatalf("failed %s lost completed review %q:\n%s", command, want, output)
				}
			}
			native := filepath.Join(repo, ".factory", "hooks.json")
			if hookReviewFileCommand(t, native) != "echo partial-review" {
				t.Fatal("review did not describe a published hook")
			}
			before, readErr := os.ReadFile(native)
			if readErr != nil {
				t.Fatal(readErr)
			}
			writeConfig(t, configPath, "apiVersion: agent-marketplace/v3\nharnesses: [factory]\n")
			output, err = executeCommand(args...)
			if err == nil || strings.Contains(output, "Hook changes:") || strings.Contains(output, "echo partial-review") {
				t.Fatalf("preflight refusal invented a completed review: %v\n%s", err, output)
			}
			after, readErr := os.ReadFile(native)
			if readErr != nil || string(after) != string(before) {
				t.Fatalf("preflight refusal changed installed bytes: %v", readErr)
			}
		})
	}
}
