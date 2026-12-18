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
	type toolCase struct {
		name, target, tools, code string
		blocked                   bool
		want                      any
	}
	factoryCases := []toolCase{
		// spec: plugin-packages/documented-factory-plugin-tool-ids
		{"single-Read", "factory", "tools: Read\n", "", false, []any{"Read"}},
		{"single-Grep", "factory", "tools: Grep\n", "", false, []any{"Grep"}},
		{"single-Glob", "factory", "tools: Glob\n", "", false, []any{"Glob"}},
		{"single-LS", "factory", "tools: LS\n", "", false, []any{"LS"}},
		{"single-Create", "factory", "tools: Create\n", "", false, []any{"Create"}},
		{"single-Edit", "factory", "tools: Edit\n", "", false, []any{"Edit"}},
		{"single-ApplyPatch", "factory", "tools: ApplyPatch\n", "", false, []any{"ApplyPatch"}},
		{"single-Execute", "factory", "tools: Execute\n", "", false, []any{"Execute"}},
		{"single-FetchUrl", "factory", "tools: FetchUrl\n", "", false, []any{"FetchUrl"}},
		{"single-WebSearch", "factory", "tools: WebSearch\n", "", false, []any{"WebSearch"}},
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
		{"unknown-devin", "devin", "tools: [Read, UnknownTool]\n", "subagent.factory.tool-unknown", true, nil},
		{"foreign-devin", "devin", "tools: [Read, Bash]\n", "subagent.factory.tool-unknown", true, nil},
		{"hook-only-devin", "devin", "tools: [Read, Task]\n", "subagent.factory.tool-unknown", true, nil},
		// spec: plugin-packages/explicit-factory-plugin-lists-retain-devin-translation-policy
		{"unmappable", "devin", "tools: [Read, Grep, Glob, LS]\n", "subagent.devin.tool-unknown", false, nil},
		{"portable", "devin", "tools: [Read, Grep, Glob]\n", "", false, []any{"read", "grep", "glob"}},
		{"comma-scalar-devin", "devin", "tools: Read, Grep\n", "", false, []any{"read", "grep"}},
		{"empty-factory", "factory", "tools: []\n", "", false, []any{}},
		{"absent-factory", "factory", "", "", false, nil},
		{"empty-devin", "devin", "tools: []\n", "", false, []any{}},
		{"absent-devin", "devin", "", "", false, nil},
	}
	for _, source := range []struct {
		format, manifestDir, subagentDir string
		cases                            []toolCase
	}{
		{"factory-plugin", ".factory-plugin", "droids", factoryCases},
		{"factory-marketplace", ".factory-plugin", "droids", factoryCases},
		{"claude-plugin", ".claude-plugin", "agents", []toolCase{
			{"bash-to-devin", "devin", "tools: [Bash]\n", "", false, []any{"exec"}},
		}},
	} {
		t.Run(source.format, func(t *testing.T) {
			for _, tc := range source.cases {
				t.Run(tc.name, func(t *testing.T) {
					repo, run := pluginCommandFixture(t, "")
					root := filepath.Dir(repo)
					sourceDir := filepath.Join(root, "factory-source")
					pluginDir := sourceDir
					if source.format == "factory-marketplace" {
						pluginDir = filepath.Join(sourceDir, "packages", "review-kit")
						writeFile(t, filepath.Join(sourceDir, ".factory-plugin", "marketplace.json"),
							`{"name":"team","plugins":[{"name":"review-kit","source":"./packages/review-kit"}]}`)
					}
					writeFile(t, filepath.Join(pluginDir, source.manifestDir, "plugin.json"), `{"name":"review-kit"}`)
					writeFile(t, filepath.Join(pluginDir, source.subagentDir, "reviewer.md"),
						"---\nname: reviewer\ndescription: Reviews changes\n"+tc.tools+"---\nReview the change.\n")
					writeConfig(t, filepath.Join(root, "home", ".agents", "config.yaml"),
						"apiVersion: agent-marketplace/v4\nharnesses: ["+tc.target+"]\n")
					writeConfig(t, filepath.Join(repo, ".agents", "config.yaml"),
						"apiVersion: agent-marketplace/v4\nmaterialization: {mode: file}\nsources:\n  team: {directory: "+
							filepath.ToSlash(sourceDir)+", format: "+source.format+"}\nresources:\n  team:\n    - plugin/review-kit\n")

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
