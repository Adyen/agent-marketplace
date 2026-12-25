## Why

Factory users can disable a marketplace-managed MCP server in Droid, but the next sync replaces its entry from registry data and re-enables it.

## What Changes

Preserve an existing managed MCP entry's local `disabled` value when syncing that same server, in every harness file that merges managed entries by in-file marker (Factory `mcp.json` is the reported case; Gemini tracks ownership outside the file and is not changed), while continuing to update its other registry-managed fields. A new server still starts with the registry value.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `harness-compilation`: MCP synchronization by in-file marker merge keeps the locally selected `disabled` state of existing managed servers.

## Impact

The merge of generated MCP servers into an existing harness file, and its regression test.

## Release note

Sync now keeps your enabled or disabled setting for an installed MCP server, for example after `/mcp` in Droid.
