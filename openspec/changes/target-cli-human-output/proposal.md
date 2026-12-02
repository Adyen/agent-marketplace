# Change: Human-friendly default output and `--json` flag for target commands

## Why

`agent-marketplace target dry-run` currently writes compact single-line JSON to standard output, which is difficult to read in a terminal. Meanwhile `target approve` already defaults to human-readable text and switches to JSON with `--json`.

## What Changes

- Make `target dry-run` print a structured, human-readable summary by default (profile, package, mappings, fragments, excluded files, requirements, manual setup, destination check, and diagnostics).
- Add `--json` to `target dry-run` to emit nicely indented `schema_version: 1` JSON preserving all existing fields and refusal semantics.
- Keep `target approve --json` and other `target` subcommands consistent with human-readable default output and indented `--json` output.

## Capabilities

### Modified Capabilities

- `target-profile-import`: Default `target dry-run` output is human-readable text; `--json` emits indented `schema_version: 1` JSON.

## Impact

- `cmd/agent-marketplace/target_dry_run.go`, `cmd/agent-marketplace/target.go`
- `cmd/agent-marketplace/target_dry_run_test.go`, `cmd/agent-marketplace/docs_contract_test.go`
- `site/docs/reference/cli.md`, `site/docs/tutorials/validate-your-first-target-package.md`

## Release note

Breaking: `target dry-run` prints a readable summary by default. Add `--json` to scripts to keep receiving the version 1 JSON report.
