## ADDED Requirements

### Requirement: Direct native package requests match the selected adapter

A Git or directory source with `source_adapter` MUST reject an explicit adapter package include for another adapter before acquisition or writes.

#### Scenario: Native source rejects mismatched adapter requests

- **WHEN** an include names another adapter, alone or alongside a matching required package
- **THEN** validation reports `v4.option-combination` with the conflicting locator and selected adapter
