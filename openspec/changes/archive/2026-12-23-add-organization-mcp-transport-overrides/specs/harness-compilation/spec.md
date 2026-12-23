## ADDED Requirements

### Requirement: Codex remote HTTP transport

Codex compilation SHALL accept `http` and `streamable-http` for remote MCP servers and emit their URL without relaxing other transport or authentication checks.

#### Scenario: Codex restores explicit HTTP after a transport override

- **WHEN** an organization removes a transport override for a Codex server with `transport: http` and sync runs
- **THEN** the managed entry MUST use the original URL instead of the helper and `sync --check` MUST report no drift

#### Scenario: Codex refuses conflicting HTTP transport declarations

- **WHEN** a remote server declares `transport: http` and a conflicting `type`
- **THEN** Codex MUST omit the server and report `mcp.codex.security-unsupported`
