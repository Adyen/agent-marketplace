# Proposal

## Why

GUI package signing is not ready for the v5.2.0 release. Keep desktop packaging available to contributors and local builders, but defer public GUI distribution until it is explicitly re-enabled.

## What Changes

- Stop tagged stable releases from building, waiting for, or publishing GUI packages.
- Keep the release payload limited to the four existing CLI binaries and `SHA256SUMS`, rejecting GUI assets and unauthorized checksum entries.
- Preserve pull-request and merge-queue GUI package, launch, signability, and updater checks, along with local packaging and installer/updater code.
- Update install guidance to direct users to the CLI while tagged releases omit desktop packages.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gui-distribution`: Tagged releases publish only the CLI payload while CI continues to package and check GUI workflow artifacts.

## Impact

Changes affect the tagged-release workflow, the release payload validator, its workflow and payload tests, the `gui-distribution` specification, and desktop installation notes. Local GUI package targets and runtime update behavior remain unchanged.

## Release note

Tagged releases no longer include desktop app packages. Use one of the CLI installation methods and run `agent-marketplace tui` to open the terminal UI.
