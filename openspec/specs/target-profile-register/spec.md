# target-profile-register Specification

## Purpose

Register delivery lets users install Marketplace packages for target profiles whose host application registers extensions through its own CLI inventory. It declares bounded literal command argv bound to an approved executable digest, proves ownership only by durable records matching live `(id, path)` inventory, journals exact previous and desired states across crashes, and removes registrations only through safe deselection or explicit interactive retirement.

## Requirements

### Requirement: Register profiles declare bounded commands and require executable approval

A `deliver: register` kind SHALL declare `identity` (`file`, `format`, `field`) and `inventory` (`command`, `items`, `id`, `path`) mappings. `register`, `unregister`, and `inventory.command` SHALL be literal argv arrays without shell interpolation. `{path}` in `register` and `{id}` in `unregister` MUST be standalone arguments. Approval MUST bind all three roles to the canonical executable path and SHA-256 digest, re-verified before each invocation.

#### Scenario: Register commands refuse when executable digest changes
- **WHEN** an approved register profile's host executable is replaced or missing before `inventory`, `register`, or `unregister` runs
- **THEN** the operation MUST refuse before invoking the executable and MUST NOT modify ownership state or host registrations

#### Scenario: Inline placeholder concatenation in register argv refuses at profile validation
- **WHEN** a register profile embeds `{id}` or `{path}` inside another argv element (such as `--id={id}`)
- **THEN** profile validation MUST reject the profile before approval or delivery

### Requirement: Option-like and unsafe registration IDs are rejected before execution

A register package's resolved registration ID MUST match `^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`. Any ID starting with `-` or `.`, containing whitespace, path separators, NUL, or control characters, or exceeding length limits MUST be refused during validation before staging, journaling, or invoking any host command.

#### Scenario: Option-like registration ID is refused before host command execution
- **WHEN** a package declares a registration ID starting with `-` (such as `--all` or `-rf`)
- **THEN** validation MUST refuse the package before staging any generation or invoking the host CLI

### Requirement: Register generations use the shared immutable package store and retain referenced generations

Register packages SHALL be built as immutable package generations in the shared package-generation store with a domain-separated register generation key. Garbage collection MUST retain every generation referenced by committed register ownership, pending register journals, or other installations until exact absence is confirmed and no references remain.

#### Scenario: Referenced register generation is retained by inventory and ownership references
- **WHEN** a register package upgrades or unregisters while its previous generation is still referenced by a pending journal or another recorded installation
- **THEN** garbage collection MUST retain that generation directory until all references are cleared and exact absence is confirmed

### Requirement: Ownership is proven only by durable records matching live inventory

Before executing `register` or `unregister`, the engine SHALL query live host inventory and classify ownership against durable ownership records. A path under the package-generation store MUST NOT be treated as ownership proof by itself, and an unowned same-ID registration MUST block installation or upgrade untouched.

#### Scenario: Unowned same-ID registration pointing under the package store is not adopted
- **WHEN** live host inventory already contains a registration for the package ID whose path lies under the package-generation store but no matching durable ownership record exists
- **THEN** sync MUST refuse the package without adopting, overwriting, or unregistering the existing host registration

### Requirement: Host-side enable and disable state remains host-owned

Register inventory reconciliation SHALL track `(id, path)` identity only. Host-side enable/disable state MUST remain host-owned and MUST NOT be toggled by sync or treated as drift or ownership loss. Disabling a target (`target disable <target-id>`) MUST NOT call `unregister`.

#### Scenario: Target disable preserves existing host registrations
- **WHEN** a user runs `agent-marketplace target disable <target-id>` for a target with owned register installations
- **THEN** Agent Marketplace MUST update user config to disable the target without invoking `unregister` or removing durable ownership records

### Requirement: Register transitions are journaled with exact previous and desired states

Every register install, upgrade, unregister, and retirement transition SHALL write a durable exact-state transaction journal recording previous and desired canonical paths, generation keys, profile identity, and approved executable digest before invoking the host command. Ownership MUST commit and the journal MUST clear only after post-command live inventory confirms the exact desired state.

#### Scenario: Failed upgrade leaving previous generation stays pending for recovery
- **WHEN** a register upgrade command fails or crashes while live inventory still reports the exact recorded previous generation path
- **THEN** the transaction journal and staged desired generation MUST remain pending and durable ownership MUST retain the previous generation until recovery completes

#### Scenario: Unexpected live inventory path halts transition without retry or rollback
- **WHEN** post-command or recovery live inventory reports a path for the package ID that matches neither the recorded previous path nor the desired generation path
- **THEN** the engine MUST keep the journal pending, report `target.register.unexpected-inventory-path`, and MUST NOT retry `register` or invoke `unregister`

### Requirement: Pending register journals refuse read-only commands without replay

When a pending register transaction journal exists, read-only commands (`status`, `sync --check`, `sync --locked`) SHALL return `dependency.recovery-required` without invoking host executables or replaying transitions. Recovery-capable commands SHALL reconcile from durable previous/desired states and live inventory, committing without re-running when desired state is live.

#### Scenario: Read-only commands refuse a pending register journal without replay
- **WHEN** a register transaction journal is pending after an interrupted transition
- **THEN** `status`, `sync --check`, and `sync --locked` MUST exit with `dependency.recovery-required` without executing any host command or mutating state

#### Scenario: Recovery completes committed ownership when desired path is already live
- **WHEN** a process crashes after the host `register` command succeeded and before ownership was committed
- **THEN** the next mutating `sync` MUST observe the exact desired canonical path in live inventory, commit durable ownership, clear the journal without re-running `register`, and allow unreferenced previous generations to be collected

### Requirement: Register retirement is explicit, interactive, and bound to a recorded installation

Disabling a target, removing a profile, or changing approval MUST NOT implicitly unregister existing host registrations. `agent-marketplace target retire <installation-id>` SHALL require interactive terminal confirmation (`yes`, rejecting `--yes`), verify live inventory matches the recorded owned path and the approved executable digest before running `unregister`, and confirm exact absence before committing removal.

#### Scenario: Retirement requires a recorded installation and interactive confirmation
- **WHEN** `agent-marketplace target retire` is invoked for an unknown installation ID, non-interactively, or with `--yes`
- **THEN** the command MUST refuse without invoking `unregister` or modifying ownership state

#### Scenario: Deselection unregisters only confirmed owned registrations
- **WHEN** a selected register package is deselected while its target remains enabled and approved
- **THEN** mutating `sync` MUST confirm the exact recorded path in live inventory, journal and run `unregister`, confirm exact absence in live inventory, commit ownership removal, and only then permit garbage collection of unreferenced generations
