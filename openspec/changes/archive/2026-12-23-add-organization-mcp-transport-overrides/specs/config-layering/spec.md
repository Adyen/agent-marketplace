## ADDED Requirements

### Requirement: Organization MCP transport policy

Only organization configuration and its trusted includes SHALL accept `mcp_transport_overrides`. It SHALL be a non-empty ordered list of rules, included fragments first. Each rule SHALL match `transport: http`, a literal HTTPS origin and a path with exactly one `{server}` segment, and use `transport: stdio`, a fixed executable name or absolute path and a string argument list containing `{server}` once as a whole argument.

#### Scenario: Writable layers cannot supply MCP transport rules

- **WHEN** a user-personal, repository-committed or personal-local root or included fragment supplies a valid transport rule
- **THEN** configuration loading MUST refuse it with `v4.layer-field`

#### Scenario: Invalid MCP transport rule

- **WHEN** an organization rule has an invalid origin, path, transport, command or argument list
- **THEN** configuration loading MUST refuse the rule before materialization

#### Scenario: Included transport rules take precedence

- **WHEN** an included rule and the containing file both match a server
- **THEN** the included rule MUST win

#### Scenario: Transport rules compare HTTPS origins and literal paths

- **WHEN** comparing a server endpoint with a rule
- **THEN** scheme and host MUST compare case-insensitively and ports MUST compare numerically, defaulting to 443 and accepting only 1 through 65535
- **AND** only literal path segments MUST match; user information, queries, fragments and percent escapes MUST NOT match
