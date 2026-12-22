# mcp-launchers Specification

## Purpose
Lets an organization run selected remote MCP servers through a local command that authenticates for them, without changing what users select.

## Requirements

### Requirement: Organization launcher policy

Organization configuration MAY declare `mcp_launchers` as a list of entries with exactly `origin` and `command`. `origin` MUST be an HTTPS origin without a path, query, fragment or user information. `command` MUST be one executable without whitespace or interpolation. Each origin MUST be declared once across the organization file and its includes, compared by scheme, host and port. Invalid configuration MUST be refused before any lock or harness write.

#### Scenario: Launcher entries are accepted from the organization file and its includes

- **WHEN** the organization file and an included fragment declare valid launchers for different origins
- **THEN** both launchers MUST be effective

#### Scenario: Invalid launcher entries are refused

- **WHEN** an entry has an unknown field, an origin that is not an exact HTTPS origin, or a command that is blank, contains whitespace or contains interpolation
- **THEN** the organization layer MUST fail with `v4.auxiliary` naming the entry
- **AND** `sync` MUST NOT write harness output

#### Scenario: Duplicate launcher origins are refused

- **WHEN** two entries in one file, or in a file and its include, declare the same origin with different letter case or an explicit default port
- **THEN** the organization layer MUST fail with `v4.auxiliary`

#### Scenario: Launcher policy is refused outside the organization layer

- **WHEN** a user, repository or repository-personal file, or a fragment included by one, contains the `mcp_launchers` key with any valid value, including an empty list or null
- **THEN** that layer MUST fail with `v4.layer-field`

### Requirement: Launcher projection

A selected standalone MCP server, including one selected through a collection, SHALL be materialized as a stdio server that runs the launcher command when its endpoint has a launcher origin and it uses HTTP transport. The entry MUST keep the server's name, description and disabled state. Its arguments MUST be the endpoint URL followed by `--header-env <Header>=<VAR>` for each header, ordered by case-insensitive header name. Its environment MUST contain one same-name reference for each variable. The entry MUST NOT contain the remote transport, URL, header or OAuth fields.

#### Scenario: Eligible server runs through the launcher in every harness

- **WHEN** a server with a header whose value is exactly `${VAR}` is selected for every supported harness
- **THEN** each harness MUST contain one entry under the original name with the launcher command, the endpoint and the header and variable names
- **AND** the Factory Droid entry MUST NOT contain `type`
- **AND** the OpenCode entry MUST use its native local type

#### Scenario: Launcher output is independent of header order

- **WHEN** the same headers are declared in a different order and `sync` runs again
- **THEN** harness files MUST remain unchanged and `sync --check` MUST succeed

#### Scenario: Description and disabled state are preserved

- **WHEN** a projected server declares a description and an explicit disabled value
- **THEN** the projected server MUST declare the same description and disabled value

#### Scenario: Collection members use the launcher

- **WHEN** a collection selects an eligible server
- **THEN** that server MUST be materialized with the launcher command

#### Scenario: Servers on other origins are unchanged

- **WHEN** a selected server uses a different scheme, host or port, or only shares a string prefix with a launcher origin
- **THEN** its entry MUST be the same as without launcher policy

### Requirement: Unsupported servers stay remote

Agent Marketplace SHALL keep a standalone server on a launcher origin remote and report the warning `mcp.launcher-not-applied` when the launcher cannot represent it. The warning MUST name the server and the reason and MUST NOT contain an endpoint, header value or credential.

#### Scenario: Unsupported server configuration stays remote with a warning

- **WHEN** a server on a launcher origin has a non-HTTP transport, a process field, an OAuth field, a harness-specific or unknown field, a URL with user information, a query, a fragment or interpolation, an `Authorization` header in any letter case, headers that differ only by letter case, an invalid header name, or a header value other than one `${VAR}` reference
- **THEN** its entry MUST be the same as without launcher policy
- **AND** the command MUST report `mcp.launcher-not-applied` without any configured value

### Requirement: Plugin members are not projected

Launcher policy MUST NOT change MCP servers delivered as members of a plugin, whether the plugin is delivered natively or decomposed.

#### Scenario: Plugin members stay remote

- **WHEN** a selected plugin contains an MCP server on a launcher origin
- **THEN** native and decomposed output MUST be the same as without launcher policy

### Requirement: Launcher policy is consistent across the lifecycle

Launcher policy MUST NOT change selections, acquisition locks or ownership rules. Every command that compares or removes harness output SHALL use the projected entry as the desired entry.

#### Scenario: Changing launcher policy leaves locks unchanged

- **WHEN** launcher policy is added and later removed with a `sync` after each change
- **THEN** the acquisition lock bytes MUST stay the same
- **AND** the entry MUST change to the launcher form and back

#### Scenario: Lifecycle commands agree on projected entries

- **WHEN** a projected entry has been synced
- **THEN** `sync --check`, `status` and `list` MUST report no pending change
- **AND** `remove` and `deinit --scope user` MUST remove the entry and keep unmanaged entries

#### Scenario: Repair uses the projected entry

- **WHEN** an unmanaged entry has the name of a projected server and `doctor --repair` runs
- **THEN** an entry equal to the projected entry MUST be adoptable without changing it
- **AND** a different entry MUST remain unchanged until the user confirms its replacement
