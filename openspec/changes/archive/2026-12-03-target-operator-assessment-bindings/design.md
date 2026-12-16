# Design: Registry-level target-profile assessment bindings in Marketplace operator configuration

## Context

Operators publishing curated Herdr App packages currently repeat `host_package_assessment_profiles` per package with hand-computed `revision_digest` and URL-encoded `source_id`.

## Decisions

- **Registry-level shorthand:** Support `target_profile_assessments` on a registry entry mapping `<target-id>` to either `builtin:<target-id>` or a registry-relative profile YAML path.
- **Exact digest binding preserved:** At reindex/refresh time, resolve the referenced profile bytes, validate them, compute the exact `targetprofile.Identity` (`source_id` + `revision_digest`), and bind every matching `<target-id>/*` package assessment to that exact identity.
- **Precedence and fail-closed errors:** Explicit `host_package_assessment_profiles` entries override registry-level defaults for the same coordinate. Unknown built-in IDs, missing paths, or mismatched `target_id`s fail closed with a clear diagnostic.
