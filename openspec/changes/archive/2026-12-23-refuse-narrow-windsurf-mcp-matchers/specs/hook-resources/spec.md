## ADDED Requirements

### Requirement: Windsurf MCP hooks are never widened

Windsurf's MCP tool events run for every tool of every MCP server and take no
matcher. A cross-harness hook whose matcher is limited to one MCP server or
tool SHALL be suppressed for Windsurf with the error
`hook.matcher-untranslatable`. It SHALL NOT be installed for every MCP tool.

#### Scenario: Windsurf refuses a narrower MCP matcher

- **WHEN** a `PreToolUse` hook with matcher `mcp__github__.*` or
  `mcp__github__create_issue` is synced for Windsurf
- **THEN** the hook MUST NOT be installed and the diagnostic MUST be the error
  `hook.matcher-untranslatable`
- **AND** a previously installed version of the hook MUST be kept, and valid
  sibling hooks MUST still be installed

#### Scenario: Windsurf installs a hook for every MCP tool

- **WHEN** a `PreToolUse` hook with matcher `mcp__.*` or `mcp__.*__.*` is
  synced for Windsurf
- **THEN** it MUST be installed under `pre_mcp_tool_use`
