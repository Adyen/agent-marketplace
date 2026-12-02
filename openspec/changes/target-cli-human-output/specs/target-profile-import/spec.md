## MODIFIED Requirements

### Requirement: Local target dry-run returns a versioned JSON report

The CLI SHALL provide `agent-marketplace target dry-run --profile <file> --source <dir> --import <file> [--destination <dir>] [--json]`. By default, the command SHALL print a human-readable summary of status, profile, package, mappings, fragments, excluded files, requirements, manual setup, destination check, and diagnostics. When `--json` is supplied, the command SHALL emit an indented JSON report using `schema_version: 1` and `status: valid` or `refused`, including `excluded_files` and `destination_check.ownership_changes`, and reserving `diagnostics` for problems.

#### Scenario: Valid local inputs produce a JSON import report

- **WHEN** an author supplies a valid profile and source containing two mapped files, a display file, and another unselected file, without a destination, with `--json`
- **THEN** the report MUST contain both mappings, `excluded_files` entries with reasons `display` and `not-selected`, `diagnostics: []`, and `destination_check` with `status: not-requested`, `conflicts: []`, and `ownership_changes: []`

#### Scenario: Refusal returns diagnostics and a nonzero exit

- **WHEN** profile, manifest, source, or destination validation refuses the import
- **THEN** the command MUST emit a report with `status: refused` (in human-readable form by default or JSON with `--json`), at least one stable problem diagnostic with the relevant source or destination path, an empty `destination_check.ownership_changes` array in JSON mode, and MUST exit nonzero

#### Scenario: Default dry-run prints human-readable summary

- **WHEN** an author runs `target dry-run` without `--json` on valid local inputs
- **THEN** the command MUST print a human-readable summary naming status, profile, package, mappings, excluded files, and destination check status, and MUST exit zero

#### Scenario: JSON flag prints indented versioned report

- **WHEN** an author runs `target dry-run --json` on valid or refused local inputs
- **THEN** the command MUST emit indented `schema_version: 1` JSON containing all report fields and exit zero on valid or nonzero on refusal
