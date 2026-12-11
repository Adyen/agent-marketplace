## Context

Every JSON MCP compiler except Windsurf builds its server entry with `compile.McpServerEntry`, which returns the entry and the set of reserved keys that `compile.ExtraKeys` keeps out of the output. Windsurf had an inline builder that reserved only the connection fields it emitted, plus `description`.

## Decisions

1. **Reuse the shared builder.** Windsurf calls `compile.McpServerEntry(server, translateMcpEnvValue, true)`, keeping its own `${env:VAR}` token translation and its existing handling of empty collections. One reserved-key list now governs every JSON MCP target, so a future connection field cannot be reserved on some targets and missed on Windsurf.
2. **Keep `disabled` permissive.** The shared builder reserves `disabled` only when the typed field is set, as on the other targets, because an extension `disabled` can only turn a server off.

## Risks

A Windsurf source that relied on an extension connection field, rather than the typed field, loses that field. The typed fields cover every documented Windsurf connection setting, and the warning names each omitted key.
