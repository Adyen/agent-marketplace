# Proposal: managed-worker-telemetry-alerts

## Why
Production runs Agent Marketplace in `management.mode: database` (`pkg/marketplace/worker/managed.go`), which currently never calls `deps.Metrics`. Even when the Helm chart's `ServiceMonitor` and `PrometheusRule` are enabled, managed refresh failures (such as a registry repeatedly failing `artifact_verification/scheduled`) produce zero refresh-failure increments and no per-registry index timestamps, so no alert fires. In addition, `AgentMarketplaceWorkerObservationsStalled` only checks `agent_marketplace_source_observations_total`, which stays at zero in database-managed mode and would false-fire as critical once `agent_marketplace_registry_last_successful_index_timestamp_seconds` is populated. Finally, `AgentMarketplaceRefreshFailures` aggregates only by `trigger`, so alerts do not identify which registry is failing.

## What Changes
- Wire `deps.Metrics` into `pkg/marketplace/worker/managed.go` so database-managed refreshes record `agent_marketplace_registry_refreshes_total`, `agent_marketplace_registry_refresh_duration_seconds`, `agent_marketplace_registry_last_successful_index_timestamp_seconds`, and per-registry consecutive refresh failures, while mapping `ErrManagedSuperseded` to `superseded` (not `failed`) and dropping per-registry gauges when a managed registry is deactivated or removed.
- Add the low-cardinality per-registry gauge `agent_marketplace_registry_consecutive_refresh_failures{registry}` to `pkg/marketplace/worker/metrics.go` (updated in both static and database-managed modes, reset to `0` on successful refresh, unchanged on `superseded`, dropped by `RemoveRegistry`).
- Update `deploy/helm/agent-marketplace/templates/prometheusrule.yaml` and `deploy/helm/agent-marketplace/values.yaml`:
  - Add `AgentMarketplaceRegistryRefreshFailing` (`prometheusRule.alerts.registryRefreshFailing`) alerting per `registry` when `agent_marketplace_registry_consecutive_refresh_failures >= threshold`.
  - Update `AgentMarketplaceWorkerObservationsStalled` so it fires only when neither `agent_marketplace_source_observations_total` nor `agent_marketplace_registry_refreshes_total` increases over the window while an index is present.
- Extend `deploy/helm/agent-marketplace/tests/prometheusrule/rules_test.yaml` and worker unit tests to prove both static and database-managed alerting scenarios.
- Update operator documentation (`site/docs/reference/marketplace-health-and-metrics.md`, `site/docs/how-to/operator/reindex-and-monitor.md`, and `deploy/helm/agent-marketplace/README.md`) to document the new metric, alert, and database-managed behavior.

## Impact
- **Code:** `pkg/marketplace/worker/metrics.go`, `pkg/marketplace/worker/worker.go`, `pkg/marketplace/worker/managed.go`, and their tests.
- **Helm chart:** `deploy/helm/agent-marketplace/values.yaml`, `deploy/helm/agent-marketplace/templates/prometheusrule.yaml`, `deploy/helm/agent-marketplace/tests/prometheusrule/rules_test.yaml`, `deploy/helm/agent-marketplace/README.md`.
- **Docs:** `site/docs/reference/marketplace-health-and-metrics.md`, `site/docs/how-to/operator/reindex-and-monitor.md`.
- **Non-goals:** Enabling `prometheusRule.enabled` in external GitOps/ArgoCD deployment repos, fixing upstream registry content failures, or adding Alertmanager routing/Grafana dashboards.

## Release note

Database-managed workers now publish refresh and index metrics, including consecutive failures by registry. The Helm chart adds `AgentMarketplaceRegistryRefreshFailing` and avoids `AgentMarketplaceWorkerObservationsStalled` alerts while database-managed refreshes advance.
