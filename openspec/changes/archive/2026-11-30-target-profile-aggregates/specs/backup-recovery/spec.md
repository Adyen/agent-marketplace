## ADDED Requirements

### Requirement: Target-profile aggregate mutations use safety backups and journaled recovery

Every target-profile aggregate mutation SHALL capture a mandatory raw-byte safety backup (retaining the five newest backups per aggregate file) and publish aggregate file and ownership-state updates through the existing transaction journal. Retention SHALL rotate after confirmed aggregate publication, including recovery; a definitively refused attempt MUST NOT displace retained backups. Read-only commands MUST refuse a pending journal with `dependency.recovery-required` without replaying writes, while recovery-capable commands MUST complete or safely unwind already-admitted writes before validating fresh inputs.

#### Scenario: Interrupted aggregate publication recovers cleanly without read-only replay
- **WHEN** a process crashes mid-publication while updating a target-profile aggregate file and its ownership record
- **THEN** a subsequent read-only `status` or `sync --check` MUST return `dependency.recovery-required` without modifying the aggregate file or ownership state
- **AND** the next mutating `sync` MUST recover the journaled transaction cleanly without losing unmanaged entries or leaving staging residue
