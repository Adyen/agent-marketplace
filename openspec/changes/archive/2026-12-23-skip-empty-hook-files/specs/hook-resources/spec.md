## ADDED Requirements

### Requirement: Hook files are created only for hook entries

Synchronization SHALL NOT create a missing shared hook file when no entry goes
into it. This includes files whose format declares a fixed member, such as
Cursor's `version`. An existing hook file SHALL keep its declared members when
its last owned entry is removed.

#### Scenario: A fully refused target gets no hook file

- **WHEN** every selected hook for a harness target is refused and the target
  has no hook file
- **THEN** sync MUST report the refusal and MUST NOT create a hook file
- **AND** a following `sync --check` MUST NOT report
  `ownership.state-missing` for that target
