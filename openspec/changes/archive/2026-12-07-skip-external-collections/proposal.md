## Why

Mirror reindex currently fails when a collection refers to a member in another registry or ref, even though the Marketplace can still publish independent valid content. This narrow change allows those unsupported collections to be omitted without weakening other ingest errors or fetching external targets.

## What Changes

- Skip each collection with an external registry/ref member and every collection that depends on it.
- Emit a structured warning and non-fatal catalog diagnostic for every omitted collection.
- Preserve the existing no-valid-resources guard when omissions leave nothing publishable.
- Leave other author-invalid collection cases and managed refresh failure sanitation out of scope.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `marketplace-publication`: Define how mirror registry ingest handles collections with unsupported external members.

## Impact

The change is limited to Marketplace ingest diagnostics and collection resolution, with unit and local Marketplace `serve reindex` coverage. It adds no dependencies, network fetches, or changes to operator configuration.

## Release note

Mirror Marketplace reindex now skips collections that target external registries or refs, along with their dependent collections, while retaining independent publishable content.
