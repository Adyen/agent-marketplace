## REMOVED Requirements

### Requirement: Unsupported external collection members do not block publication

Mirror registry ingest SHALL omit a collection whose member targets an external registry or ref, and any collection that includes it, without fetching the external target. It SHALL emit a structured warning and a non-fatal catalog diagnostic identifying each omitted collection. Independent resources and collections SHALL remain publishable. A revision with no remaining resources after these omissions MUST NOT replace the previous publication.

**Reason**: Broader invalid-import handling supersedes this narrower external-member-only requirement.
**Migration**: No migration is required; existing registry manifests use the expanded import-error handling on reindex.

#### Scenario: Reindex publishes valid content beside an unsupported external member

- **WHEN** a mirror registry reindex includes a collection with an external registry or ref member and a collection that includes it
- **THEN** reindex SHALL publish independent valid skills and collections but not either affected collection
- **AND** each omitted collection SHALL be named in the warning and catalog diagnostic

## ADDED Requirements

### Requirement: Invalid resource imports do not block publication

Marketplace registry ingest SHALL report and omit resources with isolated authoring errors it recognizes rather than aborting the registry revision. Mirror collections with malformed manifests, invalid member declarations, unresolved or unsupported references, or cyclic dependencies SHALL be omitted along with collections that depend on them. Each omitted collection SHALL produce a structured warning and a non-fatal catalog diagnostic identifying the collection by name or source path and a safe reason. Independent valid resources and collections SHALL still publish. If no resources remain after these omissions, ingest MUST refuse the revision and preserve the prior publication. Registry-level discovery and source-boundary failures, cancellation, and internal integrity failures remain fatal.

#### Scenario: Reindex publishes valid content beside invalid resources

- **WHEN** a mirror registry reindex contains invalid resource imports beside independent valid resources and collections
- **THEN** ingest SHALL publish the independent valid resources and collections but omit each invalid resource import and every collection that depends on one
- **AND** each omitted collection SHALL be named in a structured warning and non-fatal catalog diagnostic with a safe reason
- **AND** malformed individual resources SHALL be reported without preventing independent valid content from publishing

#### Scenario: No valid resources preserves publication

- **WHEN** mirror ingest omits every resource because of recognized authoring errors
- **THEN** ingest MUST refuse the registry revision
- **AND** the previous publication MUST remain current

#### Scenario: Ingest cancellation remains fatal

- **WHEN** ingest is canceled while invalid resource imports are being isolated
- **THEN** ingest MUST return the cancellation error rather than report a partial revision
