# Design: managed-worker-telemetry-alerts

## Trigger mapping for database-managed refreshes
Reuse the existing fixed `refreshTriggers` enum (`source-change`, `config-change`, `reconciliation`, `manual`, `unknown`) so `agent_marketplace_registry_refreshes_total` retains its documented label cardinality:
- `p.Operation == "scheduled"` -> `"reconciliation"`
- `p.Operation == "reconcile"` -> `"config-change"`
- any other operation -> `"unknown"`

## Per-registry refresh failure gauge
Add `agent_marketplace_registry_consecutive_refresh_failures` (`GaugeVec`, label `registry`) to `worker.Metrics`:
- Initialized to `0` when an active registry is first tracked (matching `consecutiveProbeFailures`).
- Incremented by `1` on a refresh with outcome `"failed"` for that registry (both static `processRefreshJob` and managed `processManagedRefresh`).
- Reset to `0` on a refresh with outcome `"succeeded"`.
- Left unchanged on outcome `"superseded"` so configuration/policy edits do not count as failures.
- Deleted via `RemoveRegistry(id)` when a registry leaves active configuration or is deactivated in database-managed mode.
- Never includes origins, error messages, job IDs, or credential values.

## Database-managed worker metrics wiring (`pkg/marketplace/worker/managed.go`)
- During `scheduleManaged` and `processManagedReconcile`, synchronize active managed registry IDs with `deps.Metrics`:
  - Initialize `lastSuccessfulIndex` from the registry's current publication timestamp (or `0` when never published) and ensure `consecutiveRefreshFailures` exists for active registries.
  - Call `deps.Metrics.RemoveRegistry(id)` for any previously tracked registry ID no longer active in `view.Snapshot.Registries`.
- In `processManagedRefresh`:
  - Measure refresh duration from start to completion/failure.
  - On publication success: record `RecordRefresh(trigger, "succeeded", duration)`, `RecordSuccessfulIndex(r.ID, publishedAt)`, and reset `consecutiveRefreshFailures` to `0`.
  - On `ErrManagedSuperseded`: record `RecordRefresh(trigger, "superseded", duration)` without incrementing `consecutiveRefreshFailures`.
  - On any other failure (acquisition, artifact verification, egress policy, publication conflict/fence, internal): record `RecordRefresh(trigger, "failed", duration)` and increment `consecutiveRefreshFailures` for `p.RegistryID`.

## Helm `PrometheusRule` alignment
- Add `prometheusRule.alerts.registryRefreshFailing` in `values.yaml`:
  - `enabled: true`, `for: 5m`, `severity: warning`, `threshold: 2`
- Render `AgentMarketplaceRegistryRefreshFailing` in `templates/prometheusrule.yaml`:
  - `expr: max by (registry) (agent_marketplace_registry_consecutive_refresh_failures{ <workerMetricSelector> }) >= <threshold>`
  - Description names `{{ $labels.registry }}` and notes the last published index remains available while refreshes fail.
  - Carries standard `namespace`, `release`, `severity`, and optional `ruleLabels` / `runbook_url` via existing helpers.
- Update `AgentMarketplaceWorkerObservationsStalled` expression in `templates/prometheusrule.yaml`:
  - Fire when `sum(increase(agent_marketplace_source_observations_total{...}[window])) == 0 and on() sum(increase(agent_marketplace_registry_refreshes_total{...}[window])) == 0 and on() count(agent_marketplace_registry_last_successful_index_timestamp_seconds{...}) > 0`.
  - Keeps static-mode stall detection intact while preventing false critical alerts in healthy database-managed mode where refreshes advance without source-observation cycles.
