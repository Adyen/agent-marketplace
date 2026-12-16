# Change: Add `target list` and `target show` commands for loaded target profiles

## Why

Users currently have no CLI command to discover which built-in or configured target profiles are loaded, or to inspect a profile's roots, `allowed_bases`, supported kinds, aggregates, and checks without reading Go source code.

## What Changes

- Add `agent-marketplace target list [--json]` to list built-in and configured/cached target profiles with their target ID, source, revision digest, and status.
- Add `agent-marketplace target show <target-id> [--json]` to inspect a profile's full details (label, source, revision, platforms, roots, override env var, `allowed_bases`, kinds, aggregates, checks, shipped names).
- Keep both commands strictly read-only and offline: never fetch remotes, mutate locks, or run host commands.

## Capabilities

### New Capabilities

- `target-profile-inspection`: Read-only CLI listing and inspection of built-in and loaded target profiles.

## Impact

- `cmd/agent-marketplace/target.go`, new `cmd/agent-marketplace/target_inspect.go` and tests
- `internal/pipeline/` read-only profile listing/inspection helper
- `cmd/agent-marketplace/docs_contract_test.go`, `site/docs/reference/cli.md`

## Release note

Added `agent-marketplace target list [--json]` and `agent-marketplace target show <target-id> [--json]`, read-only offline commands to list loaded target profiles and inspect a profile's roots, `allowed_bases`, kinds, aggregates, checks, and shipped names.
