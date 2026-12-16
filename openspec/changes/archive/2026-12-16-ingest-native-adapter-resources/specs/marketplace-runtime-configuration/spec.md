# Spec Delta

## ADDED Requirements

### Requirement: Mirrored registry roots can select native adapters

A registry root MAY select `source_adapter` by ID with a matching `adapter_assessments` binding and mirror acquisition. That root MUST use adapter discovery rather than harness scanning. Changes to the effective rules or selected source layout MUST cause fresh assessment even for an unchanged source commit.

#### Scenario: Native root contains nested skills

- **WHEN** an operator indexes a native adapter root containing mods and an embedded skill
- **THEN** the Marketplace publishes the assessed adapter resources with their source paths and does not list the nested skill separately

#### Scenario: Invalid or conflicting selection

- **WHEN** a native root has no matching binding, uses index-only acquisition or also selects `source_harness`
- **THEN** the operator receives a configuration diagnostic and no new publication replaces the previous catalog

#### Scenario: Rule change at the same commit

- **WHEN** the selected adapter rules change without a source commit change
- **THEN** the next refresh reassesses the native resources and preserves the last good publication if discovery fails
