# Proposal

## Why

Direct Place packages must follow the same source-bound exclusion rules as other v4 selections, and direct register packages must not enter a delivery path that only hosted Marketplace resources support. TUI collision inspection also needs to keep each target's evidence independent and treat aggregate fragments as entry claims rather than whole-file ownership.

## What Changes

- Preserve exact scoped package exclusions in the ordered v4 decision stream and apply matching user exclusions only to optional organization packages from the same source.
- Refuse direct Git and directory packages whose profile kind uses register delivery, without changing hosted Marketplace register delivery.
- Keep TUI package-inspection failures target-local and omit aggregate fragments from whole-file collision planning.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `target-profile-place`: define direct source exclusion precedence, direct register refusal, and target-scoped whole-file collision inspection.

## Impact

Changes affect v4 config adaptation, resolver exclusion policy, direct Place package admission, read-only TUI collision inspection, end-to-end and real-terminal tests, and the CLI reference.

## Release note

Direct Git and directory Place packages now follow v4 source-bound exclusions, while unsupported register delivery is refused consistently. TUI collision guidance remains available for targets whose package evidence is complete.
