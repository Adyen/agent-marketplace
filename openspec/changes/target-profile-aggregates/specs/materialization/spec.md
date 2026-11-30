## ADDED Requirements

### Requirement: Target-profile aggregate materialization plans conflicts across the whole package set

When materializing target-profile packages that include aggregate fragments, Agent Marketplace SHALL resolve unmanaged collisions and cross-package key conflicts across the entire selected set for that target root before writing placed files or aggregate files. Colliding packages MUST refuse as a unit while non-colliding sibling packages remain able to materialize.

#### Scenario: Colliding aggregate fragment refuses the package as a unit before file writes
- **WHEN** a selected target-profile package has both placed files and an aggregate fragment whose key collides with an existing unmanaged entry
- **THEN** materialization MUST refuse that package before writing either its placed files or its aggregate entries, leaving the unmanaged entry untouched
