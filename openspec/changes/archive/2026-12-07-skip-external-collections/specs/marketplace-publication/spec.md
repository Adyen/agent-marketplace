## ADDED Requirements

### Requirement: Unsupported external collection members do not block publication

Mirror registry ingest SHALL omit a collection whose member targets an external registry or ref, and any collection that includes it, without fetching the external target. It SHALL emit a structured warning and a non-fatal catalog diagnostic identifying each omitted collection. Independent resources and collections SHALL remain publishable. A revision with no remaining resources after these omissions MUST NOT replace the previous publication.

#### Scenario: Reindex publishes valid content beside an unsupported external member

- **WHEN** a mirror registry reindex includes a collection with an external registry or ref member and a collection that includes it
- **THEN** reindex SHALL publish independent valid skills and collections but not either affected collection
- **AND** each omitted collection SHALL be named in the warning and catalog diagnostic
