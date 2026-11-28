## 1. Implementation

- [ ] 1.1 Add optional `Description string` and `WithMcpDescription` to `ir.McpServer` in `pkg/harness-compilation/ir/ir.go`, preserving empty-field omission and source-revision compatibility.
- [ ] 1.2 Ingest optional MCP `description` in `pkg/harness-compilation/ingest/` (and propagate to `catalog.Entry.Description` and Marketplace index metadata) without emitting disallowed keys in native harness MCP configs.
- [ ] 1.3 Render a sanitized, secret-safe endpoint/command fallback summary in `internal/tui/detail.go` when an MCP server has an empty `Description`.

## 2. Verification

- [ ] 2.1 Add spec-annotated Go tests in `pkg/harness-compilation/` (including golden compatibility check) and `internal/tui/detail_test.go` (proving secret redaction/omission).
- [ ] 2.2 Add or extend a real-terminal TUI QA journey under `tools/tui-qa/tests/` proving MCP description and fallback summary display, and update `tools/tui-qa/README.md`.
- [ ] 2.3 Run `make validate`, `make spec-check`, and `make tui-qa`.
