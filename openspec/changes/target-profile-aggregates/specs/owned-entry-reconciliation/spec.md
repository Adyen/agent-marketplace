## ADDED Requirements

### Requirement: Profile aggregate entries support generic identity and cede tombstones

The durable ownership store SHALL support the `profile-entry` entry kind keyed by `(aggregate_file, container, key)` under profile-declared container allowlists, storing only non-secret digests and binding metadata. When a profile aggregate declares `on_edit: cede`, drifted or deleted owned entries SHALL transition to durable ceded tombstones rather than being restored or re-added.

#### Scenario: Cede policy records a non-secret tombstone without overwriting user edits
- **WHEN** a proven-owned `profile-entry` in an `on_edit: cede` aggregate is edited or deleted on disk
- **THEN** reconciliation MUST preserve on-disk bytes, remove the entry from active ownership, record a non-secret ceded tombstone bound to the package and key identity, and skip overwriting or re-adding it on future syncs
