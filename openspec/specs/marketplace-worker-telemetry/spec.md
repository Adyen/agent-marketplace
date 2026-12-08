# marketplace-worker-telemetry Specification

## Purpose
Defines the metrics and structured-log signals a Marketplace worker exposes so operators can distinguish healthy observations, source failures, refresh failures, configuration rejections, and host-budget delays, and how those signals are served on the operations listener.

## Requirements

### Requirement: Worker processes serve worker metrics on the operations listener

A `serve` process that runs the worker SHALL serve the worker metrics at `/metrics` on its operations listener. A `--role worker` process SHALL open only the operations listener and SHALL serve no route other than `/metrics` there. A `--role all` process SHALL serve each worker series exactly once on its existing operations `/metrics`. The public listener SHALL NOT serve worker metrics.

#### Scenario: A worker-only process serves worker metrics

- **WHEN** `serve --role worker` runs with `operations_listen` set and has observed a configured registry
- **THEN** `GET /metrics` on the operations address returns the source observation, refresh, host-budget delay, configuration candidate, and restart-required series, `/readyz` returns `404`, and nothing listens on the `listen` address

#### Scenario: An all-role process exposes each worker series once

- **WHEN** `serve --role all` runs and its operations `/metrics` is scraped
- **THEN** the response contains the existing API series and each worker series name exactly once, and the public listener's `/metrics` returns `404`

### Requirement: Worker signals distinguish operational conditions

Metrics and structured logs SHALL distinguish an unchanged healthy observation, a source failure, a refresh failure, a configuration rejection, and a host-budget delay. A source failure SHALL NOT be counted as a refresh failure, a host-budget delay SHALL NOT be counted as either failure, and a refresh that a newer indexing generation superseded SHALL be counted as `superseded`, not `failed`. Every finished refresh SHALL produce one `refresh finished` log record carrying the registry, trigger, outcome, and duration.

#### Scenario: An unchanged observation is reported as healthy

- **WHEN** the worker observes a registry whose tracked ref is unchanged since its last successful index
- **THEN** the `unchanged` observation count increases, the registry's last successful observation timestamp advances, its consecutive probe failure gauge is `0`, and no refresh count changes

#### Scenario: A source failure is distinct from a refresh failure

- **WHEN** one registry's ref resolution fails and another registry's clone or ingestion fails during its refresh
- **THEN** the first increases the `failed` observation count and its consecutive probe failure gauge without changing any refresh count or its last successful index timestamp, and the second increases the `failed` refresh count for its trigger and logs `refresh finished` with outcome `failed` without changing the `failed` observation count

#### Scenario: A host-budget delay is counted separately

- **WHEN** a due observation or a refresh is refused admission by a saturated host budget
- **THEN** the host-budget delay count for that operation increases, and neither the `failed` observation count nor the `failed` refresh count changes

#### Scenario: A configuration rejection is distinct from restart-required drift

- **WHEN** a running worker sees an invalid configuration replacement, and later a valid replacement that changes only a restart-required field
- **THEN** the first increases the `rejected` configuration candidate count and leaves the restart-required gauge at `0`, and the second sets the restart-required gauge to `1` without increasing the `rejected` count

#### Scenario: A superseded refresh is not a refresh failure

- **WHEN** a refresh started under an indexing generation that a newer applied candidate superseded is prevented from publishing
- **THEN** the `superseded` refresh count increases and the `failed` refresh count does not

### Requirement: Worker telemetry is low-cardinality and secret-free

Worker metric label values SHALL come only from fixed value sets and operator-configured registry IDs. Origins, hosts, commits, indexing generations, error text, job IDs, and credential values SHALL NOT appear in metric names, label values, or the metrics response. Per-registry series SHALL be removed when the registry leaves the runtime configuration.

#### Scenario: Worker metrics contain no credentials or unbounded values

- **WHEN** a registry whose origin and token environment variable carry secret values is observed, refreshed, and fails once
- **THEN** the metrics response and the worker's log records contain neither secret, and every worker label value is a configured registry ID or one of its metric's fixed values

#### Scenario: A removed registry's series are dropped

- **WHEN** a registry is removed from the runtime configuration of a running worker
- **THEN** the next metrics response contains no per-registry series labelled with that registry's ID

### Requirement: Helm worker alerts carry release identity

When prometheusRule.enabled is true, every Helm worker alert SHALL carry namespace and release labels set to the Helm release namespace and name. Custom prometheusRule.ruleLabels SHALL NOT replace either identity label. Other custom rule labels SHALL be retained.

#### Scenario: Helm alerts distinguish releases

- **WHEN** the chart renders enabled worker alerts in all and split modes for releases with the same name in different namespaces or different names in the same namespace, including custom rule labels that attempt to replace namespace and release
- **THEN** every alert carries its actual Helm release namespace and name, alert label sets distinguish the releases, and other custom rule labels remain present

### Requirement: The successful index timestamp uses stored precision

The worker SHALL publish the last successful index timestamp at the precision stored in the registry observation.

#### Scenario: A source failure keeps the published index timestamp at storage precision

- **WHEN** a worker reports a successful index whose time has sub-microsecond precision and a later source failure reads the same successful index time from storage
- **THEN** the last successful index timestamp gauge MUST retain exactly the same reported value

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
