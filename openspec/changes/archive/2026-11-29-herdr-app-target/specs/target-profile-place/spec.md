# Target Profile Place Specification Delta

## ADDED Requirements

### Requirement: CLI and TUI status surface place manual setup and unmet prerequisites distinctly
Local CLI `status` and TUI target/package inspection views SHALL display pending `manual_setup` instructions, unmet package prerequisites, verification scope/result, and drift as separate fields for installed place packages.

#### Scenario: Status distinguishes placement, manual setup, prerequisites, and drift
- **WHEN** an installed place package declares `manual_setup` entries or has an unmet prerequisite
- **THEN** CLI `status` and the TUI package detail view show the pending manual setup entries and unmet prerequisites separately from placement, verification, and file drift
- **AND** neither empty manual setup nor a passing initial-load check is presented as functional readiness

#### Scenario: TUI guides Herdr target selection, approval status, and collision remediation
- **WHEN** a user inspects an approved or colliding `herdr-app` place package in the real terminal TUI
- **THEN** the TUI displays local target/root/installation status, verification outcome, pending manual setup, and non-destructive collision remediation instructions without adopting or overwriting unmanaged files

### Requirement: Explicit target verify probes approved host version consistently
When a profile declares an approved `version_probe`, `target verify` SHALL probe and record the host version and verified-range status consistently with `sync` alongside the named verification check result.

#### Scenario: Target verify records probed host version status
- **WHEN** a user runs `target verify <target-id>%2F<kind>/<name> --installation <id>` for a profile with an approved `version_probe`
- **THEN** the command runs the approved version probe and named check and records the detected host version and verified-range status in both output and ownership state

## MODIFIED Requirements

### Requirement: Target verify runs only the named approved check

`target verify <locator> --installation <installation-id>` SHALL run only the named approved check and, when declared and approved by the profile, its `version_probe`, and record exact revisions, host-version status, the result and its evidence source, without installing, activating or repairing anything. When package files have drifted, it MUST report the drift and refuse without running a check or writing anything.

#### Scenario: Target verify refuses drifted files without running checks

- **WHEN** `target verify` runs for an installation whose files include an edit
- **THEN** it MUST report the edited path as drift and refuse, run no host command, and write no result, config, lock, approval, ownership or target file

#### Scenario: Target verify runs only the named check

- **WHEN** `target verify <locator> --installation <id>` runs for an unchanged installation whose profile declares no `version_probe`
- **THEN** it MUST run only that approved check, record its exact revisions, `unknown` host-version status, result and evidence source, and install, activate or repair nothing
