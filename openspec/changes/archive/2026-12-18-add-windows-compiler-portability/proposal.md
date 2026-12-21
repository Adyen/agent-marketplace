# Proposal

## Why

Unix-only stale-output removal prevents the harness compiler package from building on Windows even for in-memory conversion, which does not need pruning.

## What Changes

Keep the existing Unix prune implementation in a Unix-only file. Enable native Windows compiler builds and witness an in-memory conversion with exact expected output. Until a Windows pruning implementation is separately reviewed, requests for SDK materialization with pruning explicitly refuse before making filesystem changes.

This does not claim Windows SDK materialization parity, CLI support, or Windows distribution.

## Capabilities

### Modified Capabilities

- `harness-compilation`: native Windows conversion evidence and explicit refusal of unsupported pruning.

## Release note

none — extends source-only Windows contributor coverage; it does not enable Windows releases.
