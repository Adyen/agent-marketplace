# Resource Prerequisites Specification Delta

## ADDED Requirements

### Requirement: Curation sidecars declare host-scoped prerequisite kinds
Host target packages MAY declare prerequisites using target-scoped kinds (such as `herdr-app/mod:pane-switcher`) in curation sidecar `metadata.requires`, and the resolver, CLI, TUI, and Marketplace SHALL preserve existing advisory and expansion semantics without silently blocking placement or changing selection precedence.

#### Scenario: Sidecar host prerequisite is accepted and reported when unmet
- **WHEN** a `herdr-app/layout` curation sidecar declares `herdr-app/mod:pane-switcher` in `metadata.requires` and that mod is not selected
- **THEN** ingestion and resolution accept the host-scoped prerequisite kind without dropping it as `catalog.requires.invalid`
- **AND** status and install reports display the unmet prerequisite and its remediation separately from placement and manual setup
