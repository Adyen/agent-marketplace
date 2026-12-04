# Change: Validate curated target package directories directly and add `target pack`

## Why

Mod authors currently must write a `target-import/v1` manifest (`mappings:`) for `target dry-run`, then manually copy files into `packages/<target>/<kind>/<name>/payload/` and hand-translate `mappings:` into `agent-marketplace.yaml` (`files:`), and `target dry-run` cannot validate the resulting curated directory.

## What Changes

- Allow `agent-marketplace target dry-run --profile <profile> --package <dir> [--destination <dir>] [--json]` to validate a curated `packages/<target>/<kind>/<name>/` directory (`agent-marketplace.yaml` + `payload/`) directly.
- Add `agent-marketplace target pack --profile <profile> --source <dir> --import <file> --out <registry-dir>` to validate a local import and write `packages/<target>/<kind>/<name>/agent-marketplace.yaml` and byte-identical `payload/` files.
- Refuse `target pack` without writing partial files when validation fails or the target package directory already exists.

## Capabilities

### Modified Capabilities

- `target-profile-import`: Support `target dry-run --package <curated-dir>` and `target pack` to bridge local imports and curated registry packages without executing code.

## Impact

- `cmd/agent-marketplace/target_dry_run.go`, new `cmd/agent-marketplace/target_pack.go`, `cmd/agent-marketplace/target.go`
- `internal/targetprofile/`
- `cmd/agent-marketplace/docs_contract_test.go`, `site/docs/tutorials/validate-your-first-target-package.md`, `site/docs/reference/cli.md`

## Release note

Target package authors can use `target pack` to create a curated package from a validated import, then check it directly with `target dry-run --package`.
