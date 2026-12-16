# Spec Delta

## ADDED Requirements

### Requirement: Direct sources can opt into native adapter discovery

An `agent-marketplace/v4` Git or directory source MAY declare `source_adapter` by ID for its selected root. This MUST NOT implicitly select resources, grant trust, change allowed scopes or relax existing version validation. Marketplace endpoint sources and conflicting source layout selectors MUST reject this field.

#### Scenario: Explicit selection from a direct source

- **WHEN** a user selects one native mod from a Git or directory source declaring `source_adapter`
- **THEN** discovery includes that mod and sync respects the existing selection and dependency rules rather than installing every match

#### Scenario: Unsupported direct selector combination

- **WHEN** `source_adapter` is combined with a hosted endpoint or a conflicting source layout selector
- **THEN** configuration validation rejects the conflicting fields before acquisition or writes
