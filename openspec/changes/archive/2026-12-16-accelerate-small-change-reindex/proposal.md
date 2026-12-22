# Proposal

## Why

Operators wait for every configured registry when they run `serve reindex` after editing a single skill. The result must be available sooner without changing what completion means.

## What Changes

- Target a minimum 1.2x speedup in full command time on a reproducible, already indexed ten-registry workload with one skill edit.
- Compare published results as well as elapsed time. Measure cold and unchanged runs separately.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `marketplace-source-observation`: add a bounded performance requirement for manual refresh of an existing catalog.

## Impact

The Marketplace CLI, refresh worker and end-to-end verification are in scope. No new options, operator settings or wire formats.

## Release note

`serve reindex` finishes sooner after a small edit to an existing catalog. It still refreshes every requested registry before returning.
