## ADDED Requirements

### Requirement: Managed native registries retain their assessment bindings

Adoption MUST preserve `adapter_assessments` for registries with native roots. Managed refresh MUST use the accepted registry bindings and preview MUST use the draft bindings rather than startup registry entries.

#### Scenario: Managed native roots keep their assessment bindings

- **WHEN** an operator adopts a native mirror and later removes or changes the startup registry entry
- **THEN** refresh and preview discover its native resources, and valid upsert, reindex and resume operations succeed
- **AND** validation refuses a native root without a matching binding
