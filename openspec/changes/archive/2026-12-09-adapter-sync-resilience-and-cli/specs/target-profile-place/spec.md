## ADDED Requirements

### Requirement: Fresh state-root bootstrap and per-resource collision isolation

Adapter sync SHALL tolerate or safely bootstrap an absent state directory on fresh machines without failing unrelated harness sync, while continuing to fail closed on symlinked or group/world-writable state directories. An unowned file collision on one adapter resource SHALL NOT prevent clean sibling resources from syncing or hide them from the TUI.

#### Scenario: Fresh sync and partial collision isolation

- **WHEN** a user runs `sync` on a fresh machine with an untrusted adapter, then trusts the adapter and runs `sync` with one colliding resource alongside clean siblings
- **THEN** fresh `sync` SHALL succeed for skills and report `pending-trust`, and partial-collision `sync` SHALL place clean siblings while refusing the colliding path untouched

### Requirement: Complete adapter CLI visibility and concise drift-accurate status

`agent-marketplace adapter list` SHALL include configured local-directory and Git adapters alongside builtin adapters, `agent-marketplace list` SHALL surface configured and available adapter resources, and `agent-marketplace status` SHALL report adapter file drift accurately in its drift summary using adapter terminology with concise default output.

#### Scenario: Complete CLI adapter visibility and drift reporting

- **WHEN** a user configures local-directory adapters and adapter resources with one drifted file and runs `adapter list`, `list`, and `status`
- **THEN** `adapter list` and `list` SHALL include the configured adapters and resources, and `status` SHALL report adapter drift accurately with concise adapter terminology
