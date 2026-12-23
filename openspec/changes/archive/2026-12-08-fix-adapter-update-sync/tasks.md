## Tasks

- [x] Ignore non-harness (`DecisionKind < 0`) requests in `catalog.SelectedResources` (`internal/catalog/selection.go`)
- [x] Enable `EnablePlaceSync: true` in `silentSyncCollect` (`internal/pipeline/silent_sync.go`) and `resolvePriorAndDesired` (`cmd/agent-marketplace/update_selection_guard.go`)
- [x] Add unit and command regression tests tagged with the new OpenSpec scenarios
- [x] Run targeted Go tests, `ci-lint`, `spec-check`, and `specaudit gate`
