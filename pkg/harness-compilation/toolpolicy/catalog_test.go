package toolpolicy

import (
	"strings"
	"testing"
	"testing/fstest"
)

const validConcepts = `schema: 1
tools:
  shell: Run a shell command.
  file.read: Read file contents.
events:
  PreToolUse: Before a tool call runs.
`

const validCatalog = `schema: 1
harness: devin
evidence:
  checked: "2026-09-29"
  refs: [synthetic-test-fixture]
mcp:
  pattern: "mcp__{server}__{tool}"
  all: "mcp__.*"
  server_scoped: true
surfaces: [hook_matcher, subagent_tools]
tools:
  exec: {concepts: [shell]}
  read: {concepts: [file.read], surfaces: [hook_matcher]}
`

func load(t *testing.T, catalog string) error {
	t.Helper()
	_, err := loadCatalogs(fstest.MapFS{
		"concepts.yaml":       {Data: []byte(validConcepts)},
		"catalogs/devin.yaml": {Data: []byte(catalog)},
	}, "concepts.yaml", "catalogs/*.yaml")
	return err
}

// spec: harness-tool-catalogs/colliding-alias-fails-the-check
func TestCollidingAliasRejected(t *testing.T) {
	for _, tc := range []struct {
		name    string
		catalog string
	}{
		{
			name: "alias collides with a tool key",
			catalog: strings.Replace(validCatalog,
				"exec: {concepts: [shell]}",
				"exec: {concepts: [shell], aliases: [read]}", 1),
		},
		{
			name: "alias collides with another alias",
			catalog: strings.Replace(validCatalog,
				"read: {concepts: [file.read], surfaces: [hook_matcher]}",
				"read: {concepts: [file.read], surfaces: [hook_matcher], aliases: [exec2]}\n  write: {concepts: [file.read], aliases: [exec2]}", 1),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := load(t, tc.catalog); err == nil {
				t.Fatal("colliding alias accepted")
			}
		})
	}
}
