# Proposal

## Why

Windows SDK artifact writes use both metadata-only and handle-derived identities. Those forms are not comparable on Windows, so publication can fail even when the admitted objects have not changed. Staging cleanup also needs to release the native root handle before removing the staging directory.

## What Changes

Use comparable identities for output admission, staging, destination checks, and existing-file reads. Reject backslash artifact paths before any write. Extend the native contribution gate with ordinary write, overwrite, and replacement-refusal witnesses. Leave Windows pruning disabled and do not claim general SDK or CLI parity.

## Capabilities

### Modified Capabilities

- `harness-compilation`: ordinary Windows SDK artifact publication without pruning.

## Release note

SDK Materialize refuses artifact paths that contain a backslash and writes nothing from that call. Pass slash-separated artifact paths. This does not enable Windows releases.
