## Why

Stacked notifications currently render via `compositeToasts` overlaid at the top-right (`Y=1`), directly covering text in the right-hand detail pane and even overlapping open modals. At the same time, sync feedback consists only of a brief spinner in the footer followed by a 2-second `"Sync complete"` toast that disappears without telling the user what was installed, updated, removed, or skipped.

## What Changes

- Stop overlaying floating toasts on top of the right-hand detail pane or open modals; render live transient notifications in a dedicated non-overlapping notification strip (still bounded to at most 3 live notifications with independent expiry and never obscuring required controls or footer hints).
- Record concrete sync outcomes (written/installed count, removed count, warning/error counts, and per-resource change list from `materialize.Report`) into a bounded in-session activity/sync log.
- Add a scrollable Activity / Sync Log modal accessible via shortcut (`N`) and the `:` command palette so users can inspect recent notifications and exact sync results after transient notices expire.
- Update post-sync completion notices to report concrete change counts (for example `"Synced: 2 installed, 1 removed — press N for log"`).

## Capabilities

### Modified Capabilities

- `tui-rendering`: non-overlapping notification strip that never covers detail-pane text or modal bodies.
- `tui-feedback`: concrete sync summary counts and an inspectable activity/sync log modal.

## Impact

`internal/tui/composition.go`, `internal/tui/app.go`, `internal/tui/actions.go`, `internal/tui/footer.go`, `internal/tui/help.go`, `internal/tui/palette.go`, `internal/tui/keys.go`, `internal/tui/state.go`, unit tests, and `tools/tui-qa/tests/`.

## Release note

Moved TUI notifications out of the top-right detail overlay into a non-overlapping status strip and added an inspectable Activity / Sync Log modal (`N`) showing concrete per-resource sync results.
