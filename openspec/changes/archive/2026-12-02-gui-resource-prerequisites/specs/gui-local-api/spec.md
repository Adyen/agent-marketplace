## ADDED Requirements

### Requirement: Snapshot row prerequisite metadata

Each `SnapshotRow` SHALL include `implied`, `hasUnmetPrerequisites`, `requires`, and `requiredBy`. `implied` SHALL be `true` only for an expansion-selected implied Resource. `requires` SHALL list valid declared prerequisites in declaration order with kind, name, one state (`met`, `implied`, `preview`, `excluded`, or `unmet`), optional redacted hint, and optional opaque `rowId`. `hasUnmetPrerequisites` SHALL be `true` when any entry is `unmet` or `excluded`.

#### Scenario: Snapshot row exposes prerequisite states and target row identities

- **WHEN** the session snapshot contains a Resource declaring prerequisites in `met`, `implied`, `preview`, `excluded`, and `unmet` states alongside an expansion-selected implied dependent and a collection member
- **THEN** each `SnapshotRow` MUST expose the corresponding `implied`, `hasUnmetPrerequisites`, `requires`, and `requiredBy` fields in declaration order
- **AND** entries whose target Resource exists in the snapshot MUST carry that target's opaque `rowId`, while unconfigured unmet entries MUST omit `rowId`
- **AND** collection membership MUST NOT appear in `requiredBy`

### Requirement: Snapshot row prerequisite provenance and sanitization

`requiredBy` SHALL list only selected dependents from prerequisite provenance, never collection provenance, each carrying kind, name, and an optional opaque `rowId`. Registry-authored prerequisite text SHALL be sanitized of control characters and credential-bearing provider hints SHALL be redacted before serialization.

#### Scenario: Snapshot row sanitizes prerequisite text and redacts hint credentials

- **WHEN** a declared prerequisite carries control characters or a credential-bearing registry or path hint
- **THEN** the serialized `SnapshotRow` MUST strip control characters and redact URL credentials before returning the snapshot
