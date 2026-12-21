## Why

Catalog discovery hides standalone resources in Factory packages. Existing organization selections can no longer resolve a collection or its members.

## What Changes

Publish eligible standalone resources alongside each valid hosted Factory plugin. Keep package installation atomic and rejected packages isolated.

## Capabilities

### Modified Capabilities

- `marketplace-publication`: expose both choices during registry refresh.

## Impact

Hosted registries need a refresh. No consumer configuration or lock schema changes.

## Release note

After a Marketplace refresh, you can install a Factory plugin or choose its individual skills, commands, MCP servers and collections. Existing standalone selections work without changing your configuration.
