## Why

A resource that is skipped for a harness target keeps the target from pruning the output component it would have written into. That is deliberate: a skipped resource is indistinguishable from a removed one, so pruning would delete valid output. The postponement is reported for owned aggregate entries (`materialize.devin.aggregate-prune-postponed` and its Codex and OpenCode counterparts) but not for the files under a hook's namespaced support directory. A sync that refuses a hook therefore leaves stale owned support files on disk and in the manifest while its output reads as though the previous layout was fully reconciled.

## What Changes

Report postponed pruning for any blocked output component that still owns files this run does not want, with a new warning diagnostic `materialize.prune-postponed`, its catalog guidance, and a test that pins both the diagnostic and the fact that the files are kept.

## Capabilities

### Modified Capabilities

- `hook-resources`: a blocked component that keeps previously owned files must say so.

## Impact

Consumer-visible: one additional warning line on a sync that skips a resource while stale owned files remain, and only when such files exist. No configuration, lock, manifest or on-disk layout changes; pruning behaviour is unchanged.

## Release note

When a skipped resource keeps stale files from being removed, `agent-marketplace sync` now says so instead of reporting a clean reconciliation.
