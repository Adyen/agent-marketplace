## ADDED Requirements

### Requirement: OpenCode HTTP transport alias

OpenCode compilation SHALL accept `type: http` on a remote MCP server with absent or matching `transport`. Conflicting transports, local commands and unknown extensions MUST still cause `mcp.opencode.unrepresentable` for that server.

#### Scenario: OpenCode restores HTTP after an override

- **WHEN** an organization removes a transport override for a server declared with `type: http` and sync runs
- **THEN** OpenCode MUST replace the local command with the original remote URL and `sync --check` MUST report no drift
