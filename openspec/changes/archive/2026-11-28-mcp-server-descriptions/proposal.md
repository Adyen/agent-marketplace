## Why

Many MCP server entries appear in the TUI and Marketplace with completely blank descriptions because `ir.McpServer` has no `Description` field at all, unlike skills, commands, subagents, rules, and collections. When an MCP server has no authored description, the TUI detail pane also gives users no summary of what endpoint or command the server connects to.

## What Changes

- Add an optional `Description string` field (with additive constructor option `WithMcpDescription`) to `ir.McpServer` in `pkg/harness-compilation/ir`, preserving byte-stable round-trip output and historical source-revision compatibility when empty.
- Ingest optional `description` metadata from supported source layouts and propagate `McpServer.Description` into `catalog.Entry.Description` and Marketplace catalog/search `ResourceListItem.Description` (bounded and sanitized like other resource descriptions), without emitting unaccepted `description` keys into native harness MCP configs that reject unknown fields.
- In the TUI detail pane (`internal/tui/detail.go`), when an MCP server has no authored description, render a sanitized read-only connection summary (remote endpoint URL or an unambiguous stdio executable name, never command arguments, environment variable values, OAuth secrets, or HTTP header values).

## Capabilities

### Modified Capabilities

- `harness-compilation`: optional `Description` metadata on `ir.McpServer` with byte-stable omission and secret-safe handling.
- `tui-rendering`: MCP server connection summary fallback in the detail pane when description is empty.

## Impact

`pkg/harness-compilation/ir/ir.go`, `pkg/harness-compilation/ingest/`, `internal/catalog/`, `internal/marketplace/`, `internal/tui/detail.go`, unit/golden tests, and `tools/tui-qa/tests/`.

## Release note

Added optional `description` metadata support for MCP server resources and a secret-safe connection summary fallback in the TUI detail pane when an MCP server has no description.
