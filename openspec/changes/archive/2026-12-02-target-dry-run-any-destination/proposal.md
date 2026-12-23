# Change: Allow `target dry-run --destination` preview outside profile allowed bases

## Why

`agent-marketplace target dry-run --destination <dir>` currently reuses the write-time root-admission check from `target approve` and `sync`. Passing a scratch directory such as `mktemp -d` under `/tmp` or `/var/folders/...` fails with `target.approval.root-outside-allowed-bases`, even though `target dry-run` is strictly read-only and writes nothing.

## What Changes

- Allow `target dry-run --destination <dir>` to preview placement and detect unowned collisions against any existing local directory, even when it is outside the profile's `allowed_bases`.
- Keep `target dry-run` strictly read-only: write no files, directories, or ownership/approval state.
- Keep `target approve` and `sync` enforcing `allowed_bases` and canonical root containment unchanged.

## Capabilities

### Modified Capabilities

- `target-profile-import`: Relax destination base admission for read-only `target dry-run --destination` while preserving collision detection, ownership preview, and read-only guarantees.

## Impact

- `internal/pipeline/place_preview.go`
- `cmd/agent-marketplace/target_dry_run.go` and `cmd/agent-marketplace/target_dry_run_test.go`
- `site/docs/tutorials/validate-your-first-target-package.md`, `site/docs/reference/cli.md`

## Release note

`target dry-run --destination` can preview an existing directory outside the profile's allowed bases. It reports predicted claims and refuses unowned collisions without writing files or changing ownership.
