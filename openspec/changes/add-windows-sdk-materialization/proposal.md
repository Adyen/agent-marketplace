# Proposal

## Why

Windows SDK artifact writes use both metadata-only and handle-derived identities. Those forms are not comparable on Windows, so publication can fail even when the admitted objects have not changed. Staging cleanup also needs to release the native root handle before removing the staging directory.

## What Changes

Use comparable identities for output admission, staging, destination checks, and existing-file reads. Extend the native contribution gate with ordinary write, overwrite, and replacement-refusal witnesses. Leave Windows pruning disabled and do not claim general SDK or CLI parity.

## Capabilities

### Modified Capabilities

- `harness-compilation`: ordinary Windows SDK artifact publication without pruning.

## Release note

none — extends source-only Windows contributor coverage; it does not enable Windows releases.
