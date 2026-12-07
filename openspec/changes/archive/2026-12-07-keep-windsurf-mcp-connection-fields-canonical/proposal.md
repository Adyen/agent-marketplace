## Why

The shared MCP entry builder reserves every modeled MCP connection field (`command`, `args`, `env`, `url`, `transport`, `headers` and the OAuth fields), including case variants, so extension fields cannot supply an active connection setting. Claude, Cursor, Factory and Gemini already use it. Windsurf MCP compilation kept its own entry builder, which reserved a connection field only when the typed value was set. An extension `url`, `Headers` or `Command` could therefore become an active Windsurf server setting, and a case-variant `Description` passed through unchanged. Windsurf now uses the shared builder, so the requirement should name it alongside the other JSON MCP targets.

## What Changes

- Windsurf MCP compilation reserves every modeled MCP connection field and `description`, including case variants, whether or not the typed field is set. Extension fields that match are omitted with `compile.canonical-field-overrides-extra`.
- An extension `disabled` field keeps its existing handling: it can only disable a server.

## Capabilities

### Modified Capabilities

- `harness-compilation`: Windsurf joins Claude, Cursor, Factory and Gemini in refusing modeled MCP connection fields from extension fields.

## Release note

Breaking: Windsurf MCP output no longer takes `command`, `args`, `env`, `url`, `transport`, `headers`, the OAuth fields or `description` (including case variants) from extension fields, and reports `compile.canonical-field-overrides-extra` instead. Declare these settings as typed MCP fields.

## Impact

`pkg/harness-compilation/compile/windsurf` MCP output. A Windsurf MCP server whose extension fields name a modeled connection field, or a case variant of one, loses that field from `.windsurf/mcp_config.json` and reports `compile.canonical-field-overrides-extra`. Servers whose connection settings are typed are unchanged.
