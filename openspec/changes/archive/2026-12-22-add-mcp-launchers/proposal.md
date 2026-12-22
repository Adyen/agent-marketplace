## Why

Some machines cannot complete a browser login for a remote MCP server, but do have a local command that can authenticate to it. Today such a machine has to register a second, differently named server next to the one the user selected.

## What Changes

- Organization configuration can map an HTTPS origin to one local command with `mcp_launchers`.
- A selected standalone MCP server on that origin is written as a stdio entry that runs the command. Its name, selection, harnesses and lock record do not change.
- A server on that origin that the command cannot stand in for stays remote, with a `mcp.launcher-not-applied` warning.
- Plugin members are not projected.

## Capabilities

### New Capabilities

- `mcp-launchers`: organization policy for running selected remote MCP servers through a local command.

### Modified Capabilities

None.

## Impact

Organization configuration gains one optional key. Older clients reject it as an unknown field, so upgrade clients before deploying it. Lock, API and artifact formats do not change.

## Release note

Administrators can set `mcp_launchers` in the organization configuration to run selected remote MCP servers through a local command, for example one that signs in without a browser. Upgrade every client before you deploy the key: older versions reject it.
