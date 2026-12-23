## Why

Managed workspaces can require a local authentication helper for MCP servers that use HTTP elsewhere. Registering a second server breaks references by name and leaves two connections for the same service.

## What Changes

Allow an organization to route selected machine-scope HTTP MCP servers through a local stdio command. Keep the selected name, source, target harnesses and ownership intact.

## Capabilities

### Modified Capabilities

- `config-layering`: accept transport rules only in the organization layer.
- `resource-selection`: apply the rules to eligible machine-scope selections.
- `harness-compilation`: preserve explicit empty process settings in Gemini input and compile remote `http` to Codex URL entries so removing a rule restores the original connection.

## Impact

Consumer configuration, resolution, and native MCP output. No new dependencies or changes to registry, lock or ownership formats.

## Release note

Administrators can set `mcp_transport_overrides` in organization configuration to connect selected HTTP MCP servers through a local stdio helper. Skills and users keep referring to the original server names. Codex now accepts `transport: http` for remote MCP servers.
