## ADDED Requirements

### Requirement: Hosted plugin lifecycle

The CLI SHALL search, install, sync, update and remove a hosted plugin as one Marketplace selection using existing pin, security, ownership and harness target delivery policies. Hosted selection SHALL NOT require `format` on a Marketplace source or modify existing Git or directory selection semantics.

#### Scenario: Install and update one hosted package

- **WHEN** `search --kind plugin` finds a supported package and the user runs `agent-marketplace install marketplace:awesome-ai/plugin/golden-path` with that alias configured
- **THEN** the CLI MUST pin the verified revision and deliver its members to supported harness targets without a hand-authored Git source
- **AND** locked sync MUST retain that revision when a newer revision appears, while explicit update MUST advance to the permitted new revision and reconcile changed members

#### Scenario: Rejected plugin revision

- **WHEN** a previously copied command selects a revoked, policy-blocked or integrity-invalid revision
- **THEN** installation MUST fail without publishing config, lock or harness changes and MUST NOT fall back to unverified source files

#### Scenario: Remove without taking ownership

- **WHEN** a hosted plugin is installed and removed alongside user-owned files and independently selected resources
- **THEN** only solely owned package outputs MUST be pruned and user-owned files, other selections and existing local plugin configuration MUST be preserved
