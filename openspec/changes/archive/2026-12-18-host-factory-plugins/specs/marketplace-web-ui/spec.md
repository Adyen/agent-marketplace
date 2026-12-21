## ADDED Requirements

### Requirement: Browse hosted plugins

The web catalog SHALL include advertised plugins in ordinary search and offer a Plugins filter. Plugin detail SHALL show the package description, version when available, registry, revision, bundled member kinds and names, and the existing installation or unavailability controls.

#### Scenario: Find a package without knowing its source layout

- **WHEN** a user searches for `golden-path`, filters to plugins and opens the matching package
- **THEN** the result MUST identify its plugin kind and detail MUST show the bundled skills, subagents, commands and hooks present in that revision
- **AND** the install command MUST select the package rather than an individual member or Git source

#### Scenario: Unavailable package

- **WHEN** the selected plugin revision is revoked or blocked by policy
- **THEN** the page MUST replace installation controls with the applicable unavailable notice
