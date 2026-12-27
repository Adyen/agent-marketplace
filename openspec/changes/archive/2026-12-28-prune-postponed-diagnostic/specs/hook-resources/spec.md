## ADDED Requirements

### Requirement: Postponed pruning is reported

When a resource is skipped for a harness target and previously owned files under the affected output component would otherwise be pruned, sync SHALL keep those files and SHALL report a warning diagnostic that names the target and the component. Sync SHALL NOT report the diagnostic when no previously owned file is being kept.

#### Scenario: Postponed pruning is reported

- **WHEN** a target has a skipped resource and a previously owned file under the blocked component that this run does not select
- **THEN** sync MUST keep that file
- **AND** sync MUST report `materialize.prune-postponed` naming the target
- **AND** a run whose blocked component keeps nothing MUST NOT report it
