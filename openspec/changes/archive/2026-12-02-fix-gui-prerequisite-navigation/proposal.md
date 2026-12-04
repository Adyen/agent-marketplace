## Why

On a narrow desktop workspace, a prerequisite jump can move keyboard focus to a row still covered by the inspector. The inspector specification also incorrectly describes resources with dependents but no prerequisites.

## What Changes

- Dismiss the narrow inspector overlay before focusing the revealed prerequisite or dependent row.
- Preserve the docked inspector and describe its two relationship sections independently.

## Capabilities

### Modified Capabilities

- `gui-shell`: A successful prerequisite jump leaves the focused list row unobstructed when the inspector is an overlay.

## Impact

Desktop GUI navigation and its browser journey only. No local API, config format, or CLI change.

## Release note

Prerequisite jumps now close the Details overlay on narrow desktop windows so the selected resource is visible and ready to use.
