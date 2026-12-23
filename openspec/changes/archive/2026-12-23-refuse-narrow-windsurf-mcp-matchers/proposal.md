## Why

Windsurf's `pre_mcp_tool_use` and `post_mcp_tool_use` events run for every MCP tool and take no matcher. A hook limited to one server (`mcp__github__.*`) or one tool (`mcp__github__create_issue`) was installed there with the matcher dropped, and sync reported success. The hook then ran for every MCP server (#631).

## What Changes

- A hook whose matcher selects one MCP server or tool is refused for Windsurf with `hook.matcher-untranslatable`, as Cursor already does for server patterns.
- Matchers that select every MCP tool, `mcp__.*` and `mcp__.*__.*`, are still installed.
- A refused hook keeps its previously installed entry, and other hooks are still installed.

## Release note

Hooks limited to one MCP server or tool are no longer installed for Windsurf, where they ran for every MCP tool. Sync now reports `hook.matcher-untranslatable`. An entry installed by an earlier version stays until you deselect the hook or remove Windsurf from its harnesses.

## Capabilities

### Modified Capabilities

- `hook-resources`: a narrower MCP matcher is refused for Windsurf.

## Impact

`pkg/harness-compilation/hookpolicy`. A sync that selects such a hook for Windsurf now exits with an error. Other harnesses and Windsurf's shell, read, and write events are unchanged.
