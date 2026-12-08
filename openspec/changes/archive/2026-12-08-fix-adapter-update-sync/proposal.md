# Fix adapter resource sync during `update`, `install`, and `remove`

## Why

When a consumer selects adapter-scoped resources (for example `herdr-app.layout/alex`, `herdr-app.mod/cc-cat`) from a local directory or mixed source and runs `agent-marketplace update`:

1. `silentSyncCollect` (`internal/pipeline/silent_sync.go`) and `resolvePriorAndDesired` (`cmd/agent-marketplace/update_selection_guard.go`) invoke `pipeline.Sync` / `pipeline.Resolve` with `EnablePlaceSync: false`, skipping adapter materialization and failing to separate adapter-only registries from the harness catalog pass.
2. `catalog.SelectedResources` (`internal/catalog/selection.go`) passes every v4 `include` request through `DecisionKind`, which returns `ir.ResourceKind(-1)` (`"unknown"`) for adapter-scoped kinds. Those entries then fail lookup in the harness catalog and emit `warning: unknown "<name>" was selected but not found` for every selected adapter resource (and would also trigger on mixed sources even when `EnablePlaceSync` is `true`).

## What Changes

- Ignore non-harness (`DecisionKind(kind) < 0`) v4 `include` requests in `catalog.SelectedResources` so adapter-scoped and `adapter` locators never enter the harness-compilation resolver.
- Set `EnablePlaceSync: true` in `silentSyncCollect` (`internal/pipeline/silent_sync.go`) and `resolvePriorAndDesired` (`cmd/agent-marketplace/update_selection_guard.go`) so `update`, `install`, `remove`, and update selection/preview resolution consistently separate and synchronize enabled adapters.
- Add unit and command regression tests proving both scenarios.

## Release note

Fixed `agent-marketplace update`, `install`, and `remove` so adapter-scoped resources (such as `herdr-app.mod/*`) no longer emit false `unknown ... was selected but not found` warnings and enabled adapters stay synchronized during updates.
