## ADDED Requirements

### Requirement: Factory catalog publication

Hosted registry refresh SHALL discover `.factory-plugin/marketplace.json` within configured registry scope, including nested catalog roots. It SHALL resolve local entries relative to the catalog root under existing source and containment policies. A package SHALL be published as one scanned, integrity-bound revision, not a collection of independently selectable members.

#### Scenario: Nested Factory catalog

- **WHEN** `teams/.factory-plugin/marketplace.json` lists `./development/plugins/golden-path` with a Factory manifest and bundled resources
- **THEN** refresh MUST make `plugin/golden-path` searchable without relocating the catalog or exposing private members as standalone results
- **AND** a change to a bundled file MUST change the package revision and subject the changed content to existing Marketplace analysis

#### Scenario: Invalid catalog sibling

- **WHEN** a malformed package or out-of-scope catalog entry appears alongside a valid package and independent resources
- **THEN** refresh MUST omit the invalid entry, expose a safe operator diagnostic and retain the valid results without reading outside allowed scope
- **AND** cancellation and internal publication errors MUST NOT be downgraded to isolated authoring warnings
