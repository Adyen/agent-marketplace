## ADDED Requirements

### Requirement: Sync preserves local managed MCP enablement

MCP synchronization that merges into a harness file with in-file managed markers, such as Factory `mcp.json`, SHALL preserve the existing `disabled` value of an already managed MCP server with the same name. Other fields SHALL continue to update from the selected resource. A newly installed server SHALL use its selected resource's `disabled` value when present.

#### Scenario: Sync keeps a locally disabled managed server disabled

- **WHEN** an existing managed MCP server has `disabled: true` and the selected resource has `disabled: false`
- **THEN** synchronization SHALL keep `disabled: true` while updating the other selected resource fields

