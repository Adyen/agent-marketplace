## MODIFIED Requirements

### Requirement: Capabilities document and wire vocabulary

A Marketplace SHALL serve a capabilities document declaring its API major
versions, artifact schema versions, selectable resource kinds, acquisition
modes, and optional server features. The server, CLI, and generated clients
SHALL share one wire vocabulary of selectable resource kinds.

#### Scenario: Capabilities document matches the OpenAPI contract

- **WHEN** the capabilities document of a Marketplace instance is produced for a plugin-aware client
- **THEN** it MUST declare the API major versions `["v1"]`
- **AND** the artifact schema versions `["v1"]`
- **AND** its resource kinds MUST match the `resource_kinds` enum declared in
  the canonical OpenAPI document

#### Scenario: Released v5 clients retain hosted access

- **WHEN** a released v5 client without plugin support queries a Marketplace with a mixed catalog
- **THEN** discovery and capabilities MUST expose the six previously supported kinds and search MUST exclude plugins before pagination
- **AND** the client MUST still be able to find and install existing resources

#### Scenario: Capabilities document declares acquisition modes and server features

- **WHEN** the capabilities document of a Marketplace instance is produced
- **THEN** it MUST declare the index-only and mirror acquisition modes
- **AND** it MUST advertise the catalog projection contract
  (`catalog-projection-v1alpha1`) as a server feature

#### Scenario: Selectable resource kinds

- **WHEN** the selectable resource kind vocabulary is inspected
- **THEN** it MUST contain `skill`, `command`, `subagent`, `hook`, `mcpserver`,
  `collection`, `plugin` in that order
- **AND** exactly those values MUST be treated as Marketplace-selectable kinds
  while non-selectable kinds such as `rule` MUST be rejected

#### Scenario: Bidirectional kind conversion

- **WHEN** Marketplace wire kind values are converted to and from the
  harness-neutral resource representation
- **THEN** the `skill`, `command`, `subagent`, `hook`, and `mcpserver` kinds
  MUST map in both directions
- **AND** conversion into the harness-neutral representation MUST reject
  the virtual `collection` kind and unknown values

## ADDED Requirements

### Requirement: Hosted plugin identity

Hosted search and detail SHALL identify a plugin by registry, kind `plugin` and package name. Detail SHALL associate description, declared version, member kinds and names with the selected revision, not a separately fetched moving catalog.

#### Scenario: Same name across kinds

- **WHEN** an authorized viewer searches for a name shared by a skill and a plugin
- **THEN** unfiltered search MUST distinguish both results and filtering by `plugin` MUST return only the package
- **AND** plugin detail MUST return the member inventory for that revision even if another revision has different members
