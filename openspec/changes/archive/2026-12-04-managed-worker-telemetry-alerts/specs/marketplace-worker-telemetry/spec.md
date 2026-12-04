## ADDED Requirements

### Requirement: Database-managed workers emit refresh and index metrics

A worker running with `management.mode: database` SHALL record managed refresh outcomes, refresh durations, per-registry last successful index timestamps, and per-registry consecutive refresh failures on its operations `/metrics` endpoint. A managed refresh superseded by a newer registry generation or policy revision SHALL be counted as `superseded` and SHALL NOT increment failed refresh counters or consecutive refresh failures. When a managed registry is deactivated or removed, its per-registry series SHALL be dropped.

#### Scenario: Database-managed refresh records outcome, duration, and index timestamp

- **WHEN** a worker in `management.mode: database` completes one managed refresh successfully and another fails with a build or verification error
- **THEN** `agent_marketplace_registry_refreshes_total` increases for `succeeded` and `failed` respectively, the succeeded registry updates `agent_marketplace_registry_last_successful_index_timestamp_seconds` and resets `agent_marketplace_registry_consecutive_refresh_failures` to `0`, and the failing registry increments `agent_marketplace_registry_consecutive_refresh_failures` without advancing its last successful index timestamp

#### Scenario: Database-managed superseded refresh does not increment refresh failures

- **WHEN** a managed refresh is rejected as superseded because a newer registry generation or policy revision took effect
- **THEN** `agent_marketplace_registry_refreshes_total` increases for `superseded`, and neither `agent_marketplace_registry_refreshes_total{outcome="failed"}` nor `agent_marketplace_registry_consecutive_refresh_failures` increases

#### Scenario: Removed or deactivated managed registry drops per-registry series

- **WHEN** a managed registry is deactivated or removed from the active managed snapshot and the worker reconciles or schedules active registries
- **THEN** `GET /metrics` no longer contains per-registry series labelled with that registry's ID

### Requirement: Per-registry refresh failures and stalled-worker alerts cover both modes

The Helm chart `PrometheusRule` SHALL include an opt-in per-registry refresh-failure alert backed by `agent_marketplace_registry_consecutive_refresh_failures` that identifies the failing `registry` label, and `AgentMarketplaceWorkerObservationsStalled` SHALL NOT fire while `agent_marketplace_registry_refreshes_total` is advancing in database-managed mode.

#### Scenario: Per-registry consecutive refresh failures alert identifies the failing registry

- **WHEN** `agent_marketplace_registry_consecutive_refresh_failures` for a registry meets or exceeds the configured `registryRefreshFailing.threshold` for the configured `for` duration
- **THEN** `AgentMarketplaceRegistryRefreshFailing` fires carrying the Helm release `namespace`, `release`, configured `severity`, and the failing `registry` label, and stops firing once the gauge returns below threshold

#### Scenario: Stalled-worker alert does not false-fire while managed refreshes advance

- **WHEN** a worker has observed indexed registries and `agent_marketplace_source_observations_total` does not increase, while `agent_marketplace_registry_refreshes_total` increases during the configured window
- **THEN** `AgentMarketplaceWorkerObservationsStalled` does not fire, and if both `agent_marketplace_source_observations_total` and `agent_marketplace_registry_refreshes_total` remain flat for the configured `for` duration, `AgentMarketplaceWorkerObservationsStalled` fires
