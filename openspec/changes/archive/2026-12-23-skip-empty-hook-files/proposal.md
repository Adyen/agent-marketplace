## Why

When the only hook selected for Cursor is refused, sync still creates `.cursor/hooks.json` with just `{"version": 1}` and records no ownership for it. The next `sync --check` then warns `ownership.state-missing` about a file that the tool itself wrote (#808).

## What Changes

- A missing hook file is created only when a hook entry goes into it.

## Release note

Sync no longer creates an empty `.cursor/hooks.json` when every selected Cursor hook is refused. If an earlier version left a file that contains only `"version": 1`, you can delete it.

## Capabilities

### Modified Capabilities

- `hook-resources`: a missing hook file is created only for hook entries.

## Impact

`internal/materialize`. Files that already exist and targets with an installed hook are unchanged.
