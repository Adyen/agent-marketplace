# How to describe MCP servers in a registry

Add an optional `description` to each MCP server in a [registry](../../glossary.md#registry). Consumers see the description in the TUI detail pane and in hosted Marketplace listings, while compiled native harness files stay unchanged.

## Prerequisites

- A Git or directory registry using a JSON MCP layout: Claude Code, Factory Droid, Cursor, Windsurf, Devin CLI, or Gemini CLI.
- `agent-marketplace` on your `PATH`.

## 1. Open the registry's MCP file

Open the MCP configuration file for your registry's source harness:

| Source harness | MCP file |
|---|---|
| Claude Code | `.mcp.json` (or `mcp.json` when `.mcp.json` and `.claude-plugin/plugin.json` are absent) |
| Factory Droid, Cursor | `mcp.json` |
| Windsurf, Devin CLI | `mcp_config.json` |
| Gemini CLI | `.gemini/settings.json`, `gemini-extension.json`, `.gemini/gemini-extension.json`, or `.gemini/mcp.json` |

Workspace paths such as `.claude/.mcp.json` and `.cursor/mcp.json` work the same way. See the [registry layout reference](../../reference/registry-layout.md#source-paths-by-harness) for the full path rules.

Do not add `description` in Codex (`.codex/config.toml`) or OpenCode (`opencode.json` / `opencode.jsonc`) registries. Those layouts reject unknown MCP keys.

## 2. Add `description` to each server entry

Add a `"description"` string inside each server object under `"mcpServers"`. Both stdio and remote HTTP(S) servers accept it:

```json
{
  "mcpServers": {
    "docs-server": {
      "description": "Search internal engineering documentation.",
      "command": "npx",
      "args": ["-y", "@example/docs-mcp"]
    },
    "status-api": {
      "description": "Query live service health and incident status.",
      "url": "https://mcp.example.com/status"
    }
  }
}
```

Keep each description to one plain sentence. A hosted Marketplace collapses control characters and repeated whitespace into single spaces and truncates descriptions at 1,024 bytes.

## 3. Check the registry locally

From the registry root, verify that `agent-marketplace` loads each MCP server cleanly:

```bash
agent-marketplace list --from . --kind mcp
```

Typical output:

```text
REGISTRY  KIND  NAME         TAGS (metadata)  STATUS
.         mcp   docs-server                   available
.         mcp   status-api                    available
```

`list` confirms the file parses without errors. To inspect the rendered description text, configure the registry as a `directory` source (see [How to use a local registry](../use-a-local-registry.md)), run `agent-marketplace tui`, and select each MCP server. Its description appears in the right-hand detail pane.

## 4. Commit, tag, and push

Commit the updated MCP file and publish a new commit or tag as usual. See [How to version and release a registry](./version-and-release-a-registry.md).

A hosted Marketplace shows the updated description after it indexes the new commit.

## Boundaries

- **Native harness files stay unchanged.** `agent-marketplace` does not write `description` into compiled harness MCP configuration files, so strict native schemas remain valid.
- **Fallback when omitted.** Leaving `description` out keeps hosted Marketplace listings blank. When the TUI can derive a safe endpoint or executable name, the detail pane shows a connection summary: `Remote MCP server: <url>` (without credentials, query string, or fragment) for remote servers, or `Command: <executable>` (executable name only, without arguments or environment values) for stdio servers. If the URL is invalid or non-HTTP(S), or the command contains whitespace or other ambiguous syntax, the TUI leaves the summary blank.
- **String values only.** Non-string values (such as `null` or objects) and empty strings (`""`) leave the description blank.
- **Codex and OpenCode.** Neither source layout accepts `description` on MCP server entries.

## Troubleshooting

- **A server shows `malformed:` or disappears from `list`:** Confirm the registry uses a supported JSON layout (not Codex or OpenCode) and that the file is valid JSON with no duplicate keys.
- **The description is blank in the TUI or Marketplace:** Check that `"description"` is a non-empty string inside the server object under `"mcpServers"`, not at the top level of the file. In a hosted Marketplace, wait for the next reindex.

## Related documentation

- [Resource metadata reference](../../reference/resource-metadata.md#mcp-server-descriptions)
- [Registry layout reference](../../reference/registry-layout.md)
- [How to add a resource to a registry](./add-a-resource-to-a-registry.md)
