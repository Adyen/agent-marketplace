## ADDED Requirements

### Requirement: Register-mode transitions recover from durable previous and desired state journals

Every register transition SHALL inspect live inventory before journaling and persist a durable exact-state journal before `register` or `unregister`. Read-only commands MUST refuse a pending journal with `dependency.recovery-required` without invoking host executables or replaying transitions. Recovery-capable commands MUST reconcile only from durable previous and desired states and live inventory, without destructive rollback on unexpected paths.

#### Scenario: Interrupted register transition recovers without duplicating host commands or losing evidence
- **WHEN** a process crashes before or after a host `register` or `unregister` command during a journaled transition
- **THEN** read-only commands MUST return `dependency.recovery-required` without replay
- **AND** the next mutating `sync` MUST complete commit when live inventory matches the desired state, retry only when live inventory matches the previous state with valid authority, or halt pending when live inventory reports an unexpected path
