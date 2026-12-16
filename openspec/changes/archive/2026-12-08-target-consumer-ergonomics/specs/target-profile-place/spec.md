## ADDED Requirements

### Requirement: CLI search discovers Marketplace adapters and scoped resources

`agent-marketplace search` SHALL advertise `adapter-place-v1` so Marketplace adapters and scoped resources appear in the results.

#### Scenario: Search lists adapters and scoped resources

- **WHEN** a user runs `agent-marketplace search` against a Marketplace serving adapters and scoped resources
- **THEN** the command MUST display those adapters and scoped resources without requiring manual HTTP headers

### Requirement: Adapter operations resolve a sole recorded installation

`resource verify` without `--installation` and `adapter retire <adapter-id>` SHALL resolve the unique recorded installation for that adapter in the current state root. They SHALL refuse when none exists. Existing explicit installation ID forms, trust checks, and retirement confirmation remain in force.

#### Scenario: Verify and retire default to the sole active installation and refuse ambiguity

- **WHEN** a user runs `resource verify` without `--installation` or `adapter retire <adapter-id>`
- **THEN** the command MUST resolve the sole recorded installation, or refuse and name the candidate installation IDs when multiple exist

### Requirement: Sync supports adapter-only configurations

`agent-marketplace sync` SHALL allow an enabled adapter without a coding-agent harness. Existing trust, ownership, and headless skipping rules remain in force.

#### Scenario: Adapter-only configuration syncs without coding-agent harnesses

- **WHEN** a user enables a trusted adapter with eligible resources and configures no coding-agent harnesses
- **THEN** `agent-marketplace sync` MUST deliver its selected resources without requiring an unrelated harness

## MODIFIED Requirements

### Requirement: Direct selection of an unusable target refuses

`agent-marketplace install` SHALL support guided installation of a scoped adapter resource in user scope. For an admitted and available adapter it SHALL resolve the exact adapter and resource, prompt for trust if necessary, lock the selection, enable the adapter, and sync. Trust SHALL bind the exact root and host context; declining trust or running without an interactive terminal when new trust is required SHALL refuse without writes. `--yes` MUST NOT grant adapter trust. An unavailable or policy-blocked adapter MUST refuse before acquisition or config and lock mutation. Malformed or repository-scope-ineligible authored selections MUST remain errors.

#### Scenario: Direct selection of a disabled target refuses without writes

- **WHEN** `install` would need to grant new trust to a disabled or untrusted adapter without an interactive terminal, or the adapter is unavailable or policy-blocked
- **THEN** it MUST refuse before acquisition and leave configuration and acquisition locks unchanged

#### Scenario: Malformed and repository-scope selections remain errors

- **WHEN** an authored selection is malformed, or a repository root selects a place target that is eligible only for the user scope
- **THEN** the command MUST refuse with an error rather than skip the selection

#### Scenario: Guided install trusts, enables, and syncs a scoped adapter resource

- **WHEN** a user installs a scoped adapter resource in user scope, its adapter is admitted and available, and the user types `yes` at the trust prompt
- **THEN** the command MUST record the exact trust binding, lock the selection, enable the adapter, and place the resource files

#### Scenario: Declining adapter trust leaves state unchanged

- **WHEN** a user declines the guided install trust prompt
- **THEN** the command MUST refuse without changing trust, configuration, locks, or installed files
