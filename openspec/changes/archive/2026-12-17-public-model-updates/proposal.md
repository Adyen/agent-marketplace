## Why

The nightly audit reports ordinary documentation changes as failures. Cursor requires login for its model listing, and a branch left by a closed review can prevent all subsequent proposals.

## What Changes

- Discover exact model identifiers from public evidence without vendor credentials. Report gaps independently from usable inventories.
- Monitor documentation separately and consolidate drift in a tracking issue.
- Validate additions before publication and keep human edits safe without blocking future reviews.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `model-catalog-audit`: Separate discovery, documentation monitoring and validated publication.

## Impact

Nightly GitHub Actions, the audit tool, workflow checks and repository issue and PR permissions. No runtime catalog or consumer configuration changes.

## Release note

none — Maintainer automation only.
