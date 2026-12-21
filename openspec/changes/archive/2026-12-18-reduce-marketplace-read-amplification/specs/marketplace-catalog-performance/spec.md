## ADDED Requirements

### Requirement: Bounded Marketplace read diagnostics

Operations metrics SHALL expose store operation duration and outcome counts, pool connections by state and cumulative wait time, search failures by cause, registry manifest resource counts and relationship candidate counts without changing existing metrics or HTTP status behavior.

#### Scenario: Read costs are measurable without identifiers

- **WHEN** operators scrape after search, authority, manifest and relationship reads and pool contention
- **THEN** operation, pool and work-size observations MUST reflect the exercised paths with bounded labels and no queries, identifiers, digests or raw errors

#### Scenario: Failure causes remain distinct

- **WHEN** search fails with cancellation, deadline expiry, store failure, registry lookup failure or invalid results
- **THEN** each failure MUST increment one corresponding bounded cause without suppressing existing HTTP error accounting

### Requirement: Optimized reads retain authoritative behavior

The Marketplace SHALL preserve public search, manifest and relationship decisions across SQLite and PostgreSQL.

#### Scenario: Browse projection preserves winners and validation

- **WHEN** matching revisions include duplicate candidates, revocations, ranking ties or invalid off-page data
- **THEN** ordering, totals, page membership, availability, sanitization and validation failures MUST match the full search path

#### Scenario: Shared and late owners cannot escape validation

- **WHEN** a registry manifest contains repeated or shared digests and a later owner changes the restriction or a lookup fails
- **THEN** the response MUST preserve the full ownership decision and MUST NOT return unchecked content on error; collection manifests MUST retain their independent ownership checks

#### Scenario: Unknown dependents remain distinct from empty prerequisites

- **WHEN** candidates include indexed empty prerequisites, hidden and visible unknowns, aliases and path hints
- **THEN** only visible in-scope unknowns that could match MAY make `required_by` absent, and resolved relations MUST preserve visibility, order, deduplication and endpoint-specific omissions
