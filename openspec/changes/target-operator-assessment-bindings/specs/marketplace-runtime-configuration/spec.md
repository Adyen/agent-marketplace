## ADDED Requirements

### Requirement: Registries can declare target-level profile assessment bindings

Marketplace operator configuration SHALL support registry-level `target_profile_assessments` mapping a target ID to `builtin:<target-id>` or a registry-relative profile path. During indexing, the Marketplace MUST resolve the exact profile digest and assess matching target packages against it. Explicit per-package `host_package_assessment_profiles` entries MUST take precedence, and invalid bindings MUST fail closed.

#### Scenario: Registry-level binding assesses all matching target packages with exact digests

- **WHEN** a registry declares `target_profile_assessments` for `herdr-app` pointing to `builtin:herdr-app` or a profile file in the registry and `serve reindex` runs
- **THEN** the Marketplace MUST resolve the exact profile identity and publish assessments for every `herdr-app/*` package in that registry without per-package `host_package_assessment_profiles` entries

#### Scenario: Invalid or missing registry-level profile binding fails closed

- **WHEN** `target_profile_assessments` names an unknown built-in target, a missing profile path, or a profile whose `id` differs from the map key
- **THEN** configuration validation or reindex MUST fail closed with a diagnostic naming the registry and target ID
