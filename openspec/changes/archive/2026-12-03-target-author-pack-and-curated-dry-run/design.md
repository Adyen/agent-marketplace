# Design: Validate curated target package directories directly and add `target pack`

## Context

Authors currently translate between `target-import/v1` and the curated `agent-marketplace.yaml` + `payload/` layout by hand, with no way to dry-run the curated output directly.

## Decisions

- **Curated dry-run mode:** `--package <dir>` is mutually exclusive with `--source` + `--import`. It loads the curated directory through `targetprofile.LoadPackage` (read-only, no execution) and emits the same human-readable or `--json` report, including optional `--destination` preview.
- **`target pack`:** Runs the exact same `ImportLocalPackage` validation, then stages and commits `packages/<target>/<local-kind>/<name>/agent-marketplace.yaml` and `payload/` into `--out`. If the package directory already exists or validation fails, refuses before writing anything.
