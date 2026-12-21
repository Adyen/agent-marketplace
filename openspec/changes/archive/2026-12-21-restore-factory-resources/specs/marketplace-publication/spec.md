## MODIFIED Requirements

### Requirement: Factory catalog publication

Hosted refresh SHALL discover `.factory-plugin/marketplace.json` throughout configured roots, resolving local entries relative to the catalog under existing containment policies. Each valid package SHALL remain one scanned, integrity-bound plugin revision. Refresh SHALL also publish discoverable Factory resources and eligible collections at its root under ordinary standalone naming, duplicate, analysis and acquisition rules.

#### Scenario: Nested Factory catalog

- **WHEN** `teams/.factory-plugin/marketplace.json` lists `./development/plugins/golden-path` with a Factory manifest and bundled resources
- **THEN** refresh MUST make `plugin/golden-path` and its standalone skills searchable without relocating the catalog
- **AND** a change to a bundled file MUST change the package revision and subject the changed content to existing Marketplace analysis

#### Scenario: Standalone selection from a Factory package

- **WHEN** a mirrored Factory package provides a skill, an MCP server and a collection referencing standalone resources
- **THEN** users MUST be able to select the individual resources or collection without installing the plugin
- **AND** selecting the plugin MUST NOT implicitly select standalone coordinates

#### Scenario: Invalid catalog sibling

- **WHEN** a malformed package or out-of-scope catalog entry appears alongside a valid package and independent resources
- **THEN** refresh MUST omit the invalid entry, expose a safe operator diagnostic and retain the valid results without reading outside allowed scope
- **AND** cancellation and internal publication errors MUST NOT be downgraded to isolated authoring warnings
