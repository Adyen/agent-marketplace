## MODIFIED Requirements

### Requirement: Destination preview is read-only and uses place collision rules

When supplied, `--destination` SHALL name an existing local directory, including temporary or scratch directories outside the profile's `allowed_bases`. The command MUST preview conflicts and ownership using the same rules as place delivery, MUST refuse unowned collisions even when bytes are identical, and MUST NOT create or repair destination or ownership state. `ownership_changes` SHALL list only predicted ownership transitions; a new claim uses `{destination_path, action: claim}` and an unchanged already-owned path is omitted.

#### Scenario: Destination collision refuses without adopting identical bytes

- **WHEN** one mapped path in a requested destination contains an unowned file with identical bytes while another mapped path could otherwise be claimed
- **THEN** the report MUST identify the collision, refuse the whole package, set `destination_check.ownership_changes` to `[]`, and leave the existing file and ownership state unchanged

#### Scenario: New destination paths report predicted claims

- **WHEN** an existing canonical destination admitted by the profile is supplied and mapped paths require new ownership
- **THEN** each predicted new claim MUST appear in `destination_check.ownership_changes` with its destination path and `action: claim`, without publishing files or ownership state

#### Scenario: Unchanged owned paths are not new claims

- **WHEN** a supplied destination already owns a mapped path and its bytes and mode are unchanged
- **THEN** that path MUST be omitted from `destination_check.ownership_changes`

#### Scenario: Refused whole-package preview has no ownership changes

- **WHEN** any mapped path causes a destination preview to refuse the package
- **THEN** `destination_check.ownership_changes` MUST be `[]` even if other mapped paths could individually be claimed

#### Scenario: Dry-run leaves all existing state unchanged

- **WHEN** a valid import is previewed with or without an admitted destination, or validation refuses
- **THEN** the command MUST NOT change or create target files, consumer configuration, acquisition locks, approval, ownership state, cache, registry data, or other application state

#### Scenario: Local dry-run needs no configuration, approval, acquisition, or host execution

- **WHEN** valid local profile, source, and import files are available without organization configuration, approval, or an installation
- **THEN** the command MUST complete using only those local inputs, MUST NOT acquire a source or acquisition lock, MUST fetch or create no locks, MUST run no probes, host commands, package code, substitutions, or installers, and MUST NOT claim that the package works at runtime

#### Scenario: Destination preview accepts an existing directory outside allowed bases

- **WHEN** an author supplies `--destination` pointing to an existing directory outside the profile's `allowed_bases` (such as a temporary directory under `/tmp`)
- **THEN** `target dry-run` MUST preview predicted claims and unowned collisions without refusing on `root-outside-allowed-bases`, and MUST leave the destination and all application state unchanged

#### Scenario: Non-existent or non-directory destination still refuses

- **WHEN** `--destination` does not exist or is not a directory
- **THEN** `target dry-run` MUST refuse with `target.import.destination-invalid`, set `destination_check.ownership_changes` to `[]`, and exit nonzero
