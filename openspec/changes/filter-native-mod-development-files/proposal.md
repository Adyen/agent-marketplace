# Proposal

## Why

Native mods include tests that reference examples and sibling files. Treating those tests as runtime payload can reject a whole registry. A successful import also needs to distinguish separately installed companions from bundled files.

## What Changes

Support bounded basename exclusions, apply the Herdr development-file convention to native mods and surface manual setup for owner-grouped sources. Preserve existing destination permissions and runtime validation.

## Capabilities

### Modified Capabilities

- `native-adapter-ingestion`: exclude development files during selection and distinguish optional companion resources from declared dependencies.

## Impact

Adapter readers, the built-in Herdr App adapter, direct and hosted native discovery, tests and adapter reference. No curated package or destination format changes.

## Release note

Native Herdr imports skip development files and keep recipes and previews out of the installed payload. Setup notes flag separate support directories and companion mods.
