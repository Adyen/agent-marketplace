## ADDED Requirements

### Requirement: Codex remote HTTP transport

Codex compilation SHALL accept `http` and `streamable-http` for remote MCP servers and emit their URL without relaxing other transport or authentication checks.

#### Scenario: Codex restores explicit HTTP after a transport override

- **WHEN** an organization removes a transport override for a Codex server with `transport: http` and sync runs
- **THEN** the managed entry MUST use the original URL instead of the helper and `sync --check` MUST report no drift

### Requirement: Gemini MCP process field presence

Gemini ingestion SHALL preserve explicit empty argument lists and environment mappings on standalone MCP servers.

#### Scenario: Gemini preserves empty process settings on remote servers

- **WHEN** a Gemini source specifies `args: []` or `env: {}` on a remote server
- **THEN** OpenCode compilation MUST still reject the incompatible fields rather than treating them as absent

#### Scenario: Gemini Marketplace content identity stays stable

- **WHEN** a Marketplace v1 registry revision is published or rebuilt from Gemini input with empty process fields
- **THEN** the canonical artifact MUST retain the historical null encoding for empty `Args` and `Env` so the attested content digest continues to match
