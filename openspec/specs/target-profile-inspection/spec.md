# target-profile-inspection Specification

## Purpose
Read-only CLI listing and inspection of built-in and loaded target profiles: `agent-marketplace target list` and `agent-marketplace target show` let users discover which profiles are loaded and inspect a profile's roots, `allowed_bases`, kinds, aggregates, and checks without fetching registries or mutating state.

## Requirements

### Requirement: Users can list available target profiles

The CLI SHALL provide `agent-marketplace target list [--json]`. It MUST list all built-in target profiles and all configured/cached target profiles with each profile's target ID, source, revision digest, and local status. The command MUST be strictly read-only and MUST NOT fetch registries, mutate locks, or run host commands.

#### Scenario: Target list shows built-in and loaded profiles offline

- **WHEN** a user runs `agent-marketplace target list` without network access or consumer configuration
- **THEN** the command MUST succeed, list built-in profiles including `herdr-app`, and make no filesystem, lock, or network writes

### Requirement: Users can inspect a target profile definition

The CLI SHALL provide `agent-marketplace target show <target-id> [--json]`. It MUST display the profile's identity, platforms, user root defaults and override variable, `allowed_bases`, kinds, aggregates, checks, and shipped names. Unknown target IDs MUST exit nonzero with a clear diagnostic.

#### Scenario: Target show displays built-in profile details

- **WHEN** a user runs `agent-marketplace target show herdr-app` (or with `--json`)
- **THEN** the command MUST display `herdr-app`'s roots, `HERDR_APP_HOME` override, `allowed_bases`, kinds, and aggregates without fetching or mutating state

#### Scenario: Target show refuses an unknown target ID

- **WHEN** a user runs `agent-marketplace target show unknown-app`
- **THEN** the command MUST exit nonzero and report that no matching target profile was found
