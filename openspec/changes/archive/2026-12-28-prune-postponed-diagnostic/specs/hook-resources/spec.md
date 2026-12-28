## ADDED Requirements

### Requirement: Postponed pruning is reported

When a resource is skipped for a harness target, sync SHALL postpone the manifest-driven removal of previously owned outputs for that target, and SHALL report a warning diagnostic naming the target when at least one previously owned output that this run does not select is still present with the bytes the manifest recorded. Sync SHALL NOT report the diagnostic when no such output is present.

#### Scenario: Postponed pruning is reported

- **WHEN** a target has a skipped resource and a previously owned file under the blocked component that this run does not select
- **THEN** sync MUST keep that file
- **AND** sync MUST report `materialize.prune-postponed` naming the target
- **AND** a run that has no eligible stale output anywhere in the target MUST NOT report it
