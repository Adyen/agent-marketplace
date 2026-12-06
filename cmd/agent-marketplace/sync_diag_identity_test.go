package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// writeUndocumentedTransportMCP writes a `.mcp.json` holding one remote MCP
// server per name, each requesting a transport outside Devin's documented
// http/sse vocabulary, plus a credential-shaped marker in its url and in an env
// value. The Devin compiler skips each entry with mcp.devin.transport-unsupported.
//
// WHY THIS CODE. The test needs a diagnostic that is still SeverityError after
// bead agent-marketplace-pu6b, which moved the scoped allowed-tools codes
// (skill.devin.tool-unknown and its subagent sibling) from error to warning.
// pu6b explicitly did NOT reverse the eight hook.devin.*/mcp.devin.* codes that
// REMOVE a desired aggregate entry, and mcp.devin.transport-unsupported is one
// of them: dropping the transport instead would silently default it. That
// severity is additionally pinned, independently of this file, by
// TestSyncExitCodeForSkippedDevinAggregateEntries in sync_devin_exit_test.go,
// so a future downgrade fails loudly there first rather than quietly turning
// this test vacuous.
func writeUndocumentedTransportMCP(t *testing.T, repoDir string, names ...string) {
	t.Helper()
	entries := make([]string, 0, len(names))
	for _, name := range names {
		entries = append(entries, `    "`+name+`": {
      "url": "https://NOT-A-REAL-HOST-`+name+`.invalid/mcp",
      "transport": "websocket",
      "env": {"API_TOKEN": "NOT-A-REAL-ENV-`+name+`-c0ffee"}
    }`)
	}
	writeFile(t, filepath.Join(repoDir, ".mcp.json"), `{
  "mcpServers": {
`+strings.Join(entries, ",\n")+`
  }
}
`)
}
