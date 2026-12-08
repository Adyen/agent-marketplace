# Change: Subgroup adapter resources per adapter under Adapters in the TUI

## Why

When multiple adapters or many resources for an adapter (such as Herdr App mods and layouts) are configured, listing every adapter row and resource flat under a single `Adapters` header makes the list hard to scan and prevents collapsing one adapter's resources without collapsing every other adapter.

## What Changes

- Under the top-level `Adapters` section in the TUI resource list, render one foldable depth-1 subgroup header per adapter (for example `herdr-app`, `pending-app`) showing the count of rows belonging to that adapter, with the adapter's status row and its resource rows nested at depth 2.
- Support folding and unfolding each adapter subgroup independently with existing fold controls (`Enter`, `za`, `h`, `l`), folding the parent `Adapters` section to hide all adapter subgroups, and search filtering that displays only adapters with matching rows while preserving pre-search fold state once cleared.

## Impact

- Affected specs: `tui-navigation`
- Affected code: `internal/tui/flatitems.go`, `internal/tui/place_view.go`, `internal/tui/place_view_test.go`
- Affected TUI QA: `tools/tui-qa/tests/herdr-app-place.spec.ts`, `tools/tui-qa/README.md`

## Release note

Grouped adapter status and resource rows into foldable per-adapter subgroups beneath `Adapters` in the TUI, with independent folding per adapter and search filtering that preserves pre-search fold state.
