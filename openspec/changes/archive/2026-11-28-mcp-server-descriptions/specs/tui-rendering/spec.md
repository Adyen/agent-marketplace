## ADDED Requirements

### Requirement: MCP detail pane falls back to a secret-safe connection summary

When the TUI detail pane displays an MCP server whose `Description` is empty and whose canonical resource is loaded, it SHALL display a sanitized summary of its remote endpoint URL (without credentials) or stdio command instead of leaving the description area blank. It SHALL NEVER render environment variable values, HTTP header values, or OAuth client secrets in that fallback summary. If the stdio command contains whitespace, the detail pane SHALL omit the fallback rather than guess where an executable path ends and inline arguments begin.

#### Scenario: Undescribed MCP server renders a secret-safe summary in detail

- **WHEN** a user selects an MCP server with an empty description that configures either a remote URL with secret headers or an unambiguous stdio command with secret environment variables
- **THEN** the detail pane MUST show the sanitized remote URL or stdio command summary
- **AND** it MUST NOT display header values, environment variable values, or OAuth secrets
