## MODIFIED Requirements

### Requirement: Registries can declare target-level profile assessment bindings

Marketplace operator configuration SHALL support registry-level `adapter_assessments` mapping an adapter ID to `builtin:<adapter-id>` or a registry-relative adapter file path. During indexing, the Marketplace MUST resolve the exact adapter digest and assess matching adapter resources against it. Explicit per-resource `host_resource_assessment_adapters` entries MUST take precedence, and invalid bindings MUST fail closed.

#### Scenario: Registry-level binding assesses all matching target packages with exact digests

- **WHEN** a registry declares `adapter_assessments` for `herdr-app` pointing to `builtin:herdr-app` or an adapter file in the registry and `serve reindex` runs
- **THEN** the Marketplace MUST resolve the exact adapter identity and publish assessments for every `herdr-app/*` resource in that registry without per-resource `host_resource_assessment_adapters` entries

#### Scenario: Invalid or missing registry-level profile binding fails closed

- **WHEN** `adapter_assessments` names an unknown built-in adapter, a missing adapter path, or an adapter whose `id` differs from the map key
- **THEN** configuration validation or reindex MUST fail closed with a diagnostic naming the registry and adapter ID
