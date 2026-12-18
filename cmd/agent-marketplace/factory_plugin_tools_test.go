package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestFactoryPluginDroidTools(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	cases := []struct {
		name, target, tools, code string
		blocked                   bool
		want                      any
	}{
		// spec: plugin-packages/documented-factory-plugin-tool-ids
		{"all-documented", "factory", "tools: [Read, Grep, Glob, LS, Create, Edit, ApplyPatch, Execute, FetchUrl, WebSearch]\n", "", false,
			[]any{"Read", "Grep", "Glob", "LS", "Create", "Edit", "ApplyPatch", "Execute", "FetchUrl", "WebSearch"}},
		{"reviewer", "factory", "tools: [Read, Grep, Glob, LS]\n", "", false, []any{"Read", "Grep", "Glob", "LS"}},
		{"comma-scalar-factory", "factory", "tools: Read, Grep\n", "", false, []any{"Read", "Grep"}},
		// spec: plugin-packages/factory-plugin-read-only-category
		{"category", "factory", "tools: read-only\n", "", false, "read-only"},
		{"category-refused", "devin", "tools: read-only\n", "subagent.security-restriction-unsupported", true, nil},
		// spec: plugin-packages/unknown-factory-plugin-tool-remains-blocked
		{"unknown", "factory", "tools: [Read, UnknownTool]\n", "subagent.factory.tool-unknown", true, nil},
		{"hook-only", "factory", "tools: [Read, Task]\n", "subagent.factory.tool-unknown", true, nil},
		// spec: plugin-packages/explicit-factory-plugin-lists-retain-devin-translation-policy
		{"unmappable", "devin", "tools: [Read, Grep, Glob, LS]\n", "subagent.devin.tool-unknown", false, nil},
		{"portable", "devin", "tools: [Read, Grep, Glob]\n", "", false, []any{"read", "grep", "glob"}},
		{"comma-scalar-devin", "devin", "tools: Read, Grep\n", "", false, []any{"read", "grep"}},
		{"empty-factory", "factory", "tools: []\n", "", false, []any{}},
		{"absent-factory", "factory", "", "", false, nil},
		{"empty-devin", "devin", "tools: []\n", "", false, []any{}},
		{"absent-devin", "devin", "", "", false, nil},
	}
	for _, source := range []string{"factory-plugin", "factory-marketplace"} {
		t.Run(source, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					repo, run := pluginCommandFixture(t, "")
					root := filepath.Dir(repo)
					sourceDir := filepath.Join(root, "factory-source")
					pluginDir := sourceDir
					if source == "factory-marketplace" {
						pluginDir = filepath.Join(sourceDir, "packages", "review-kit")
						writeFile(t, filepath.Join(sourceDir, ".factory-plugin", "marketplace.json"),
							`{"name":"team","plugins":[{"name":"review-kit","source":"./packages/review-kit"}]}`)
					}
					writeFile(t, filepath.Join(pluginDir, ".factory-plugin", "plugin.json"), `{"name":"review-kit"}`)
					writeFile(t, filepath.Join(pluginDir, "droids", "reviewer.md"),
						"---\nname: reviewer\ndescription: Reviews changes\n"+tc.tools+"---\nReview the change.\n")
					writeConfig(t, filepath.Join(root, "home", ".agents", "config.yaml"),
						"apiVersion: agent-marketplace/v4\nharnesses: ["+tc.target+"]\n")
					writeConfig(t, filepath.Join(repo, ".agents", "config.yaml"),
						"apiVersion: agent-marketplace/v4\nmaterialization: {mode: file}\nsources:\n  team: {directory: "+
							filepath.ToSlash(sourceDir)+", format: "+source+"}\nresources:\n  team:\n    - plugin/review-kit\n")

					checkDiagnostics := func(phase, output, prefix string) {
						t.Helper()
						for _, code := range []string{"subagent.factory.tool-unknown", "subagent.devin.tool-unknown", "subagent.security-restriction-unsupported"} {
							if got := strings.Contains(output, prefix+code); got != (code == tc.code) {
								t.Errorf("%s diagnostic %s present=%v, want %v:\n%s", phase, code, got, code == tc.code, output)
							}
						}
					}
					output, err := run("inspect", "plugin/review-kit")
					if err != nil || !strings.Contains(output, "subagent/reviewer") {
						t.Errorf("inspect did not report the reviewer: %v\n%s", err, output)
					}
					checkDiagnostics("inspect", output, tc.target+" (")

					output, err = run("sync", "--no-backup")
					if (err != nil) != tc.blocked {
						t.Errorf("sync error=%v, want blocked=%v:\n%s", err, tc.blocked, output)
					}
					checkDiagnostics("sync", output, "")

					dir, key := ".factory/droids", "tools"
					if tc.target == "devin" {
						dir, key = ".devin/agents", "allowed-tools"
					}
					file := filepath.Join(repo, filepath.FromSlash(dir), "review-kit-reviewer.md")
					if tc.blocked {
						if _, err := os.Lstat(file); !os.IsNotExist(err) {
							t.Errorf("blocked reviewer was not absent: %v", err)
						}
						return
					}
					data, err := os.ReadFile(file)
					if err != nil {
						t.Fatal(err)
					}
					var frontmatter map[string]any
					_, afterOpen, opened := strings.Cut(string(data), "---\n")
					header, _, closed := strings.Cut(afterOpen, "\n---\n")
					if !opened || !closed {
						t.Fatalf("reviewer is missing frontmatter:\n%s", data)
					}
					if err := yaml.Unmarshal([]byte(header), &frontmatter); err != nil {
						t.Fatal(err)
					}
					if got, present := frontmatter[key]; present != (tc.want != nil) || !reflect.DeepEqual(got, tc.want) {
						t.Errorf("%s = %#v (present=%v), want %#v:\n%s", key, got, present, tc.want, data)
					}
				})
			}
		})
	}
}
