# Preserve Place evidence through reporting

## Why

Reporting-only prerequisite inspection happens after a successful Place commit, so failure to read its ownership evidence must not turn an advisory result into a sync failure. Scoped metadata is also available independently of archive-backed setup notes and should remain useful when an archive exceeds the existing byte ceiling.

## What Changes

- Preserve post-commit placement and continue independent sync work when prerequisite evidence cannot be read, while reporting a target-specific warning.
- Retain opted-in scoped metadata and published evidence when an evidence archive exceeds the current artifact limit, omitting only archive-backed manual setup.

## Impact

- Affected capabilities: `target-profile-place`, `marketplace-api`.
- Admission, transaction, cancellation, identity validation, archive-download behavior, payload shape, and configured limits remain unchanged.

## Release note

Place sync warns when it cannot read prerequisite evidence after placement and continues independent work. Marketplace browse and detail still show published evidence when the archive exceeds the current size limit, but omit setup notes they cannot read.
