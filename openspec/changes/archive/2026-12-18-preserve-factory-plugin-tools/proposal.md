# Preserve Factory plugin droid tools

## Why

Plugin droids can fail Factory inspection and sync for documented tool IDs such as `LS`. The same path mistakes `tools: read-only` for a literal tool name, losing the restriction on some harness targets.

## What Changes

Recognize Factory tool lists and the read-only category in direct packages and Factory catalog entries. Keep unknown-tool refusals. Clarify the author reference without adding duplicate catalog entries.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `plugin-packages`: packaged Factory droids retain native tool semantics during inspection and delivery.

## Impact

Factory package decoding, plugin inspection, sync and tool documentation. No new consumer configuration fields, hosted discovery or changes to target translation policy.

## Release note

Factory plugin droids can use documented tool IDs such as `LS` and `Execute` and the `read-only` category. Targets that cannot enforce read-only mode refuse the droid instead of giving it default tools.
