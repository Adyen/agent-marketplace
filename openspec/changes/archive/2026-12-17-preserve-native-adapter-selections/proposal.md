## Why

Direct sources can silently skip a request for a different adapter. Managed registries lose the assessment binding on adoption.

## What Changes

Report conflicting package requests before acquisition. Keep native registry bindings with the managed roots during validation, preview and refresh.

## Capabilities

### Modified Capabilities

- `consumer-config-format`: reject conflicting native package requests.
- `marketplace-runtime-configuration`: retain adopted native bindings.

## Impact

The admin registry draft and snapshot carry the existing registry binding map. No migration or new approval is required for existing non-native registries.

## Release note

Direct sources now report requests for the wrong adapter. Managed native registries keep their assessment bindings after you remove the startup registry list.
