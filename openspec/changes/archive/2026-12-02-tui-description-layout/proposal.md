## Why

The selected resource summary is fixed to the right of the resource list. Users need a full-width list and a summary below it without losing their selection or repeating the layout choice each session.

## What Changes

- Add `d` and the command palette action "Toggle description layout" to switch between side-by-side and stacked resource summaries.
- Persist the selected layout in user TUI preferences, retaining side-by-side for existing files without a layout.
- Separate the stacked list and summary with a full-width horizontal rule.
- Limit stacked summary fields to Kind, Name, and Status while retaining description, collection summary, and malformed-resource errors below.
- Place stacked key hints beside the fields when space allows, falling back to the hint line below on narrow panes.
- Keep full detail fields, selection, mouse navigation, and notification visibility intact.

## Capabilities

### Modified Capabilities

- `tui-rendering`: switchable resource summary layouts and layout-neutral summary wording.

## Impact

Resource-list rendering, detail summaries, keybindings, command palette, footer hints, mouse and text-selection geometry, user TUI preferences, documentation, Go tests, benchmarks, and the real-terminal preview-selection journey.

## Release note

Press `d` or use "Toggle description layout" in the command palette to move the resource summary below the list. The stacked summary shows Kind, Name, and Status with compact key hints, and the TUI remembers your layout choice.
