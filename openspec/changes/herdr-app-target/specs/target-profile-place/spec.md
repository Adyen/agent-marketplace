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
