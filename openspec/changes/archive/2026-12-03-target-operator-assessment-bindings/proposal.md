# Change: Registry-level target-profile assessment bindings in Marketplace operator configuration

## Why

Marketplace operators currently must compute a profile's SHA-256 digest, percent-encode its `source_id`, and repeat a 7-line `host_package_assessment_profiles` block for every individual `(kind, name)` package in `marketplace.yaml`. That does not scale for registries with many mods or layouts.

## What Changes

- Allow registries in `marketplace.yaml` to declare target-level assessment profile bindings (for example `target_profile_assessments: {herdr-app: builtin:herdr-app}` or a registry-relative profile path).
- Resolve the exact profile bytes and SHA-256 digest at `serve reindex` / refresh time and publish assessments for all matching `<target-id>/*` packages in that registry.
- Keep explicit `host_package_assessment_profiles` entries supported and taking precedence over registry-level defaults.

## Capabilities

### Modified Capabilities

- `marketplace-runtime-configuration`: Add registry-level `target_profile_assessments` bindings resolving `builtin:<target-id>` or registry-relative profile paths at reindex time.

## Impact

- `pkg/marketplace/config/`, `pkg/marketplace/ingest/`
- `site/docs/tutorials/serve-your-first-target-package.md`, `site/docs/reference/marketplace-operator-configuration.md`

## Release note

Marketplace operators can bind a target profile once per registry in `marketplace.yaml` instead of entering an exact profile identity for each package.
