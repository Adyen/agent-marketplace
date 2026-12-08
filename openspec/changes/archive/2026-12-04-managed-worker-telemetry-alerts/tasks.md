## 1. Worker metrics & database-managed wiring

- [x] 1.1 Add `agent_marketplace_registry_consecutive_refresh_failures{registry}` gauge and helper methods to `pkg/marketplace/worker/metrics.go`, wired into `RemoveRegistry` and `Collectors`.
- [x] 1.2 Update static-mode refresh completion/failure in `pkg/marketplace/worker/worker.go` to update `consecutiveRefreshFailures` (reset on success, increment on failure, unchanged on superseded).
- [x] 1.3 Wire `deps.Metrics` into `pkg/marketplace/worker/managed.go` for active registry tracking/removal, `RecordRefresh`, `RecordSuccessfulIndex`, and `consecutiveRefreshFailures` on succeeded/failed/superseded managed refreshes.
- [x] 1.4 Add spec-tagged Go tests proving managed refresh success/failure, superseded non-failure, removed/deactivated registry cleanup, and secret-free labels.

## 2. Helm PrometheusRule & promtool verification

- [x] 2.1 Add `prometheusRule.alerts.registryRefreshFailing` to `deploy/helm/agent-marketplace/values.yaml` and render `AgentMarketplaceRegistryRefreshFailing` in `deploy/helm/agent-marketplace/templates/prometheusrule.yaml`.
- [x] 2.2 Update `AgentMarketplaceWorkerObservationsStalled` in `deploy/helm/agent-marketplace/templates/prometheusrule.yaml` so advancing `agent_marketplace_registry_refreshes_total` suppresses false positives in database-managed mode while still firing when both observations and refreshes stall.
- [x] 2.3 Extend `deploy/helm/agent-marketplace/tests/prometheusrule/rules_test.yaml` and Helm Go chart tests (with `// spec:` annotations) to prove `AgentMarketplaceRegistryRefreshFailing` and database-managed `AgentMarketplaceWorkerObservationsStalled` behavior.

## 3. Docs & validation

- [x] 3.1 Update `site/docs/reference/marketplace-health-and-metrics.md`, `site/docs/how-to/operator/reindex-and-monitor.md`, and `deploy/helm/agent-marketplace/README.md` with the new metric, alert, and database-managed behavior.
- [x] 3.2 Run `make validate`, `deploy/helm/agent-marketplace/tests/prometheusrule/run.sh`, `make spec-check`, and archive `managed-worker-telemetry-alerts` before final merge.
