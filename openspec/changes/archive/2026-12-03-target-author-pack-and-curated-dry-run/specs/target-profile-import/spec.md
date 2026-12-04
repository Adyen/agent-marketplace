## ADDED Requirements

### Requirement: Authors can dry-run curated package directories directly and pack validated imports

`agent-marketplace target dry-run` SHALL accept `--package <curated-dir>` (mutually exclusive with `--source` and `--import`) to validate a curated `agent-marketplace.yaml` and `payload/` directory directly without changing state. The CLI SHALL also provide `agent-marketplace target pack --profile <file|builtin:<id>> --source <dir> --import <file> --out <registry-dir>` to write a validated curated package, refusing without partial writes on error or existing destination.

#### Scenario: Curated package directory validates directly with target dry-run

- **WHEN** an author runs `agent-marketplace target dry-run --profile builtin:herdr-app --package <curated-dir>`
- **THEN** the command MUST validate `agent-marketplace.yaml` and `payload/` against the profile, report mappings, fragments, and optional destination preview, and leave all files unchanged

#### Scenario: Curated dry-run refuses malformed package requirements

- **WHEN** `target dry-run --package` reads an otherwise valid curated package whose `metadata.requires` contains an entry that does not conform to the author import requirement syntax
- **THEN** it MUST refuse with `target.import.package-invalid`, identify `metadata.requires`, and leave all files unchanged

#### Scenario: Target pack writes a curated registry package from a validated import

- **WHEN** an author runs `agent-marketplace target pack --profile builtin:herdr-app --source <dir> --import <file> --out <registry-dir>` with valid inputs
- **THEN** the command MUST create `packages/herdr-app/<local-kind>/<name>/agent-marketplace.yaml` and byte-identical `payload/` files that immediately pass `target dry-run --package`

#### Scenario: Target pack refuses invalid imports or existing package directories without partial writes

- **WHEN** `target pack` receives an invalid import or the target package directory under `--out` already exists
- **THEN** the command MUST exit nonzero and leave `--out` unchanged
