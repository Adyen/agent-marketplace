## Why

After a transport override is removed, OpenCode rejects `type: http` and keeps the old local command.

## What Changes

Accept the HTTP alias for remote MCP servers without dropping unrelated fields or accepting conflicting transports.

## Capabilities

### Modified Capabilities

- `harness-opencode`: Restore the remote URL on rollback.

## Impact

OpenCode compilation and sync. No changes to registry contents or acquisition locks.

## Release note

OpenCode now restores the original URL when you remove a transport override for a server declared with `type: http`.
