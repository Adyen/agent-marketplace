## Why

An individual malformed resource import can currently abort an entire registry revision, hiding independent content that is still valid. Isolating recognized authoring errors at the affected resource or collection boundary lets reindex continue safely without relaxing source-boundary or internal integrity failures.

## What Changes

- Isolate recognized malformed collection manifests, invalid member declarations, and unresolved, unsupported, or cyclic collection references.
- Omit dependent collections and emit structured warnings and non-fatal diagnostics with safe reasons.
- Keep independent valid resources and collections publishable, while refusing an all-invalid revision.
- Preserve fatal handling for registry/source-boundary failures, cancellation, and internal integrity failures.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `marketplace-publication`: Define isolated handling for authoring errors in resource imports and collection graphs.

## Impact

The change affects collection discovery, Marketplace ingest, and local `serve reindex` coverage. Existing strict collection-discovery APIs remain strict; one additive handler API is used by Marketplace ingest. No external dependencies or remote services are added.

## Release note

Marketplace reindex now skips recognized invalid resource imports and dependent collections while continuing to publish independent valid content.
