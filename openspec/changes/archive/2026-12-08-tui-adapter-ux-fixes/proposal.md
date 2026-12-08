# Change: TUI adapter UX and safety fixes

## Why

Interactive user testing of the adapter/resource TUI surfaces revealed six sharp defects:
1. Saving the Harness modal (`H`) silently overwrote `harnesses:`/`targets:` without preserving configured adapter IDs, deleting enabled adapters from user/project config.
2. Pressing `Space` on an adapter row, adapter resource row, or `Adapters` subgroup header opened broken skill/bulk toggle modals that errored with `v4.edit-source: registry.ref: git sources require an explicit ref` or showed all-zero bulk counts.
3. The preview pane rendered `Kind: skill` and `space = toggle` for adapters and adapter resources instead of their actual kind (`adapter` or `<adapter>/<kind>`) and read-only hint (`enter = full view`).
4. Owned file drift on placed adapter resources was hidden in the TUI list row, preview pane, and search filter.
5. The search bar match counter excluded matched adapter rows (showing `0 matches` while displaying matching adapters), and adapter search text hardcoded `"enabled"` even for disabled adapters while omitting `"adapter"` and drift state.
6. Wrapped list rows snapped continuation lines to column 0 instead of preserving indentation.

## What Changes

- Preserve existing non-harness adapter entries in `harnesses:`/`targets:` when saving from the TUI Harness modal (`H`).
- Deny `Space` toggling for adapter and adapter-resource rows (`RowTogglePlaceManaged`) and `place:*` sections, showing an informative toast and hiding `space = toggle` hints.
- Report accurate `KindLabel()` (`adapter` or `<adapter>/<kind>`), `Status()` (including `disabled` and `drifted`), and preview `Drift:`/`Unmet requires:` fields for adapter and adapter-resource rows.
- Surface owned-file drift (`!` glyph and `drifted` status) and accurate search text (`adapter`, actual `enabled`/`disabled`, `drift`/`drifted` paths) in `internal/tui/place_view.go`.
- Count matched adapter rows in the TUI search bar match count.
- Preserve leading indentation on wrapped list continuation lines.

## Release notes

- Preserve configured adapter IDs when saving target harnesses from the TUI harness modal (`H`).
- Show accurate adapter/resource kinds, owned-file drift indicators, search match counts, and hanging list indentation in the TUI, and prevent unsupported `Space` toggles on adapter rows.
