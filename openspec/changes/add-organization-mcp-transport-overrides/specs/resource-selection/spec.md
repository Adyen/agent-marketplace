## ADDED Requirements

### Requirement: Machine MCP transport selection

For a selected standalone machine-scope HTTP MCP server, the first matching organization rule SHALL replace only its connection with the configured stdio command and arguments. The server identifier MUST match `[A-Za-z0-9][A-Za-z0-9_-]*`. One final slash MAY be present. This policy MUST NOT select additional resources, alter acquisition locks or affect repository output.

#### Scenario: Sync changes transport without renaming

- **WHEN** an administrator adds a rule matching a selected server and runs sync
- **THEN** the same server key MUST use the local command with the captured identifier, without a second HTTP entry
- **AND** a subsequent sync check MUST report no drift and removing the policy and syncing MUST restore HTTP

#### Scenario: Only plain machine HTTP connections are eligible

- **WHEN** servers include a repository selection, a nonmatching URL, a disabled server, a different transport or custom authentication settings
- **THEN** these connections MUST remain unchanged while an eligible selection uses the first matching rule

#### Scenario: Unsupported connections stay remote with a warning

- **WHEN** an enabled machine server matches the origin and path but lacks explicit HTTP transport or has headers, OAuth, process, harness-specific or unknown settings
- **THEN** the original entry MUST be retained with `mcp.transport-not-applied` naming the server and reason without endpoint or setting values

#### Scenario: Explicit empty process fields prevent an override

- **WHEN** a matching remote server declares `args: []` or `env: {}`, including in a Gemini source
- **THEN** the rule MUST NOT replace the connection or bypass target validation, even if a valid sibling is projected

#### Scenario: Transport overrides apply to machine collections only

- **WHEN** a collection selects an eligible server at machine scope and a project selects the same endpoint
- **THEN** the machine entry MUST use the helper and the project output MUST NOT change

#### Scenario: Plugin members keep their transport

- **WHEN** a native or decomposed plugin includes a matching server
- **THEN** the rule MUST NOT affect the plugin member

#### Scenario: Transport overrides follow the selection lifecycle

- **WHEN** an administrator changes a rule and the user syncs
- **THEN** `sync --check`, `list` and `status` MUST agree on drift and the acquisition lock MUST remain unchanged
- **AND** `remove` and `deinit` MUST remove the managed entry and preserve handwritten entries

#### Scenario: Repair recognizes the transport override

- **WHEN** `doctor --repair --yes` inspects an unmanaged entry with the selected server name
- **THEN** it MUST only adopt an exact match of the projected entry without modifying the file
