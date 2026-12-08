# Design

1. **`internal/catalog/selection.go` (`SelectedResources`)**:
   - In the `config.V4SelectionExplicit` branch, compute `kind := DecisionKind(decision.Request.Kind)` and `continue` if `kind < 0`.
   - Keep `HasExplicitSelection` unchanged so a `required: true` group containing only adapter-scoped explicit includes still counts as explicit and does not trigger legacy auto-select-all of harness resources.

2. **`internal/pipeline/silent_sync.go` (`silentSyncCollect`)**:
   - Pass `EnablePlaceSync: true` in `ResolveOptions` so `update`, `install`, and `remove` run the same deployed adapter separation and placement sync as `sync`.
   - When no adapters are enabled (`len(ec.PlaceTargets) == 0`), `syncDeployedPlace` remains a no-op (only checking collection skip warnings).

3. **`cmd/agent-marketplace/update_selection_guard.go` (`resolvePriorAndDesired`)**:
   - Pass `EnablePlaceSync: true` in both `priorOptions` and `desired` `ResolveOptions` so `update` selection refusal checks and `update --dry-run` / `--include-diff` previews separate adapter-only registries and adapter/place Marketplace pins consistently with `sync`.
