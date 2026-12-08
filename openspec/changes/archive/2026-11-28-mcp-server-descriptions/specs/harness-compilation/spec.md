## ADDED Requirements

### Requirement: Optional MCP server description metadata preserves native output compatibility

`ir.McpServer` SHALL support an optional `Description` metadata string ingested from source layouts that provide it and propagated to catalog discovery and Marketplace listings. When `Description` is empty, canonical and native compilation outputs SHALL remain byte-identical to existing golden outputs, and compiling an MCP server with a non-empty `Description` SHALL NOT emit a `description` key into native harness MCP configuration files whose schemas disallow it.

#### Scenario: MCP server description propagates to catalog without breaking native MCP compilation

- **WHEN** a source bundle declares an MCP server with an optional `description` field alongside one without a description
- **THEN** ingestion MUST populate `McpServer.Description` for the described server and leave it empty for the undescribed server
- **AND** compiling both servers to native harness MCP outputs MUST remain valid and byte-identical for the undescribed server without leaking unsupported keys into strict native schemas
