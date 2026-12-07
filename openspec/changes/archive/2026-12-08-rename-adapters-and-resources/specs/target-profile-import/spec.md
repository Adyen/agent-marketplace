## MODIFIED Requirements

### Requirement: Local target dry-run returns a versioned JSON report

The CLI SHALL provide `agent-marketplace resource validate --adapter <file|builtin:<id>> --source <dir> --import <file> [--destination <dir>] [--json]`. By default, the command SHALL print a human-readable summary of status, adapter, resource, mappings, fragments, excluded files, requirements, manual setup, destination check, and diagnostics. When `--json` is supplied, the command SHALL emit an indented JSON report using `schema_version: 1` and `status: valid` or `refused`, including `excluded_files` and `destination_check.ownership_changes`, and reserving `diagnostics` for problems.

#### Scenario: Valid local inputs produce a JSON import report

- **WHEN** an author supplies a valid adapter and source containing two mapped files, a display file, and another unselected file, without a destination, with `--json`
- **THEN** the report MUST contain both mappings, `excluded_files` entries with reasons `display` and `not-selected`, `diagnostics: []`, and `destination_check` with `status: not-requested`, `conflicts: []`, and `ownership_changes: []`

#### Scenario: Refusal returns diagnostics and a nonzero exit

- **WHEN** adapter, manifest, source, or destination validation refuses the import
- **THEN** the command MUST emit a report with `status: refused` (in human-readable form by default or JSON with `--json`), at least one stable problem diagnostic with the relevant source or destination path, an empty `destination_check.ownership_changes` array in JSON mode, and MUST exit nonzero

#### Scenario: Default dry-run prints human-readable summary

- **WHEN** an author runs `resource validate` without `--json` on valid local inputs
- **THEN** the command MUST print a human-readable summary naming status, adapter, resource, mappings, excluded files, and destination check status, and MUST exit zero

#### Scenario: JSON flag prints indented versioned report

- **WHEN** an author runs `resource validate --json` on valid or refused local inputs
- **THEN** the command MUST emit indented `schema_version: 1` JSON containing all report fields and exit zero on valid or nonzero on refusal

### Requirement: Import manifests and package identity are strict

The manifest SHALL be one strict YAML document with exact `apiVersion: agent-marketplace.io/resource-import/v1` and exactly one each of `adapter_id`, `kind`, and `name`. Each `mappings` item has only the required string fields `source_path` and `destination_path`. Each optional `fragments` item has only the required string fields `aggregate` and `source_path` and must be valid for an aggregate bound to the kind. `mappings` MUST be non-empty unless the kind declares aggregates and has no `into` directories and the manifest supplies non-empty valid `fragments`; only then MAY `mappings` be empty or omitted. Duplicate keys, aliases/merge keys, unknown fields, and malformed values MUST refuse.

#### Scenario: Malformed import manifests refuse before accepting a package

- **WHEN** a manifest has a duplicate key, alias or merge key, unknown field, invalid API version, or malformed mapping values
- **THEN** the command MUST refuse with a stable diagnostic naming the manifest or offending field and MUST NOT accept any mapping

### Requirement: Package identity follows the target-profile name grammar

`adapter_id` and the local kind SHALL each be 1–64 ASCII bytes, start with lowercase `a`–`z`, and continue only with lowercase letters, digits, or `-`. `name` SHALL be 1–128 ASCII bytes, start with a lowercase letter or digit, and continue only with lowercase letters, digits, `.`, `_`, or `-`. `kind` SHALL be exactly `<adapter_id>/<local-kind>` and match the adapter identity.

#### Scenario: Invalid or mismatched package identity refuses

- **WHEN** an identity uses disallowed characters or length, or its `adapter_id` or scoped `kind` does not match the adapter
- **THEN** the command MUST refuse with a stable diagnostic naming the invalid identity or field

### Requirement: Authors can dry-run curated package directories directly and pack validated imports

`agent-marketplace resource validate` SHALL accept `--resource <curated-dir>` (mutually exclusive with `--source` and `--import`) to validate a curated `agent-marketplace.yaml` and `payload/` directory directly without changing state. The CLI SHALL also provide `agent-marketplace resource pack --adapter <file|builtin:<id>> --source <dir> --import <file> --out <registry-dir>` to write a validated curated resource, refusing without partial writes on error or existing destination.

#### Scenario: Curated package directory validates directly with target dry-run

- **WHEN** an author runs `agent-marketplace resource validate --adapter builtin:herdr-app --resource <curated-dir>`
- **THEN** the command MUST validate `agent-marketplace.yaml` and `payload/` against the adapter, report mappings, fragments, and optional destination preview, and leave all files unchanged

#### Scenario: Curated dry-run refuses malformed package requirements

- **WHEN** `resource validate --resource` reads an otherwise valid curated resource whose `metadata.requires` contains an entry that does not conform to the author import requirement syntax
- **THEN** it MUST refuse with `target.import.package-invalid`, identify `metadata.requires`, and leave all files unchanged

#### Scenario: Target pack writes a curated registry package from a validated import

- **WHEN** an author runs `agent-marketplace resource pack --adapter builtin:herdr-app --source <dir> --import <file> --out <registry-dir>` with valid inputs
- **THEN** the command MUST create `resources/herdr-app/<local-kind>/<name>/agent-marketplace.yaml` and byte-identical `payload/` files that immediately pass `resource validate --resource`

#### Scenario: Target pack refuses invalid imports or existing package directories without partial writes

- **WHEN** `resource pack` receives an invalid import or the destination resource directory under `--out` already exists
- **THEN** the command MUST exit nonzero and leave `--out` unchanged
