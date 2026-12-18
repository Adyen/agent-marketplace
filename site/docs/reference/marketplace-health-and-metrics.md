# Marketplace health and metrics reference

This page describes the health, readiness, and metrics endpoints of a hosted Marketplace server. Operators use it to configure load balancer checks, container probes, and Prometheus scraping.

## Endpoints

| Path | Listener | Purpose |
|---|---|---|
| `/healthz` | public | Process liveness. Does not check storage. |
| `/readyz` | API/all operations | Readiness: configuration authority, revocations, metadata store, and blob store. |
| `/metrics` | operations | API metrics and, when the process runs a worker, worker metrics. |

All three accept `GET` and `HEAD`.

## `/healthz`

Returns `200` with this body while the process is running:

```json
{"status": "ok"}
```

`/healthz` skips the configuration authority and availability checks that other public routes run, so it answers even when the server cannot serve the catalog. It suits load balancer checks that only need to know the process is up.

## `/readyz`

Returns `200` with this body when every readiness check passes:

```json
{"status": "ready"}
```

The checks run in this order, and the first failure returns `503`:

1. Configuration authority matches `management.mode`. On failure the body is `{"error":"configuration authority unavailable"}`.
2. The revocations stored in the metadata database match the revocations in the operator configuration.
3. The instance record exists in the metadata store.
4. The blob store answers a probe within 2 seconds.

Failures of checks 2 to 4 return `{"error":"not ready"}`. Container startup and readiness probes target this endpoint on the API operations listener. A worker-only operations listener does not serve `/readyz`.

## `/metrics`

The endpoint serves the Prometheus text format and, when the scraper asks for it, OpenMetrics. It exposes these application series:

| Metric | Type | Labels | Description |
|---|---|---|---|
| `agent_marketplace_requests_total` | counter | `listener`, `method`, `route`, `code` | HTTP requests handled. |
| `agent_marketplace_request_duration_seconds` | histogram | `listener`, `method`, `route` | HTTP request duration in seconds, with the Prometheus default buckets. |
| `agent_marketplace_active_requests` | gauge | `listener` | HTTP requests in progress. |
| `agent_marketplace_public_request_duration_seconds` | histogram | `method`, `route`, `code` | Full public request stack duration, including the configuration authority and availability checks. Buckets: 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10 seconds. |
| `agent_marketplace_request_phase_duration_seconds` | histogram | `phase` | Duration of individual public request phases, with the same buckets as the public stack histogram. |
| `agent_marketplace_metadata_read_duration_seconds` | histogram | `operation`, `outcome` | Wall time of each metadata read operation, including pool acquisition and any local work within the operation. |
| `agent_marketplace_metadata_reads_total` | counter | `operation`, `outcome` | Completed metadata read operations, not individual SQL statements. |
| `agent_marketplace_search_failures_total` | counter | `cause` | One sample per search-processing failure. This does not change HTTP status or count requests rejected before search processing. |
| `agent_marketplace_manifest_resources` | histogram | none | Declared resources in each validated registry manifest, before ownership lookup and digest deduplication. |
| `agent_marketplace_relation_candidates` | histogram | none | Candidate rows returned by reverse relationship reads, before visibility and root matching. |
| `agent_marketplace_metadata_pool_connections` | gauge | `state` | Current `open`, `in_use`, and `idle` connections from one metadata pool snapshot. Open includes in-use and idle connections. |
| `agent_marketplace_metadata_pool_waits_total` | counter | none | Cumulative metadata database connection pool waits since the metadata connection pool opened, from `database/sql` pool statistics. |
| `agent_marketplace_metadata_pool_wait_seconds_total` | counter | none | Cumulative metadata database connection pool wait time in seconds since the metadata connection pool opened, from `database/sql` pool statistics. |
| `agent_marketplace_source_observations_total` | counter | `outcome` | Source observations: `changed`, `unchanged`, or `failed`. |
| `agent_marketplace_source_observation_duration_seconds` | histogram | none | Duration of completed source observations. |
| `agent_marketplace_registry_refreshes_total` | counter | `trigger`, `outcome` | Refreshes by trigger (`source-change`, `config-change`, `reconciliation`, `manual`, `unknown`) and outcome (`succeeded`, `failed`, `superseded`). |
| `agent_marketplace_registry_refresh_duration_seconds` | histogram | `outcome` | Duration of completed refreshes by outcome. |
| `agent_marketplace_host_budget_delays_total` | counter | `operation` | Admission delays for `observation` or `refresh`; each delayed due observation is counted once regardless of poll frequency, while each refused refresh admission is counted once; these are not source or refresh failures. |
| `agent_marketplace_config_candidates_total` | counter | `outcome` | Runtime configuration candidates: `applied`, `rejected`, or `apply_failed`. |
| `agent_marketplace_config_restart_required` | gauge | none | `1` while startup-owned configuration differs from the running process; otherwise `0`. |
| `agent_marketplace_registry_last_successful_observation_timestamp_seconds` | gauge | `registry` | Unix timestamp of each registry's last successful observation. |
| `agent_marketplace_registry_last_successful_index_timestamp_seconds` | gauge | `registry` | Unix timestamp of each registry's last successful index. A series appears on the first static-mode observation or when database-managed registry metrics are synchronized. A `0` value means the registry has not yet indexed successfully. |
| `agent_marketplace_registry_consecutive_probe_failures` | gauge | `registry` | Consecutive failed source probes for each registry. |
| `agent_marketplace_registry_consecutive_refresh_failures` | gauge | `registry` | Consecutive failed refreshes for each registry. A successful refresh resets the value; superseded refreshes leave it unchanged. |

Label values:

- `listener`: `public` or `operations`.
- `method`: the lowercase HTTP method (for example `get` or `head`), or `unknown` for a non-standard method.
- `route`: the registered route pattern that matched, for example `/api/v1/search` or `/api/v1/resources/`. Requests that match no route use `unmatched`. Raw request paths never become label values.
- `code`: the response status code, for example `200` or `404`.
- `phase`: `authority`, `availability`, `catalog_read`, `catalog_availability`, or `catalog_response`.
- Metadata read `operation`: `authority`, `search`, `registry_index`, `manifest_owners`, `relation_candidates`, or `relation_visibility`.
- Metadata read `outcome`: `ok`, `cancelled`, `deadline`, `invalid` (undecodable stored data), or `error`.
- Search failure `cause`: `cancelled`, `deadline`, `store`, `registry`, or `invalid`. A decoding failure can mark both the read and the search as `invalid`. If a revision fails validation after a successful read, the search reports `cause="invalid"` but the read retains `outcome="ok"`.
- Worker counter labels use only the fixed values listed above. The `registry` label is only the operator-configured registry ID. Worker metrics never label or expose origins, hosts, commits, generations, error text, job IDs, or credential values. Removed registry IDs are deleted from the per-registry gauges.

The two public stack histograms observe only public listener requests and carry no `listener` label. A phase sample is recorded only when that phase actually ran: `authority` runs on every public route except `/healthz`, `availability` only in `database` management mode on non-admin routes, and the `catalog_*` phases only on the catalog route, with `catalog_availability` skipped when a matching conditional request short-circuits the page read. Phase values are independent observations, not slices of a shared budget; they do not sum to the full stack duration.

Use the search cause counters to distinguish cancellations and deadlines from store, registry and data failures; response time alone cannot distinguish them. Compare changes in pool waits and cumulative wait time under matched load before attributing slow metadata reads to pool contention. These metrics do not record queries, raw errors, or resource identities.

The endpoint also exposes the standard Go runtime (`go_*`) and process (`process_*`) collectors.

The three `listener`-labeled series observe requests inside the configuration authority and availability middleware. Public requests that fail the configuration authority check, or the availability check in `database` management mode, receive a `503` before they reach the instrumented router, so they still do not appear in those series. `agent_marketplace_public_request_duration_seconds` wraps those checks, so its `code` label records the early `503` responses and its `route` label carries the registered pattern or `unmatched`.

An increasing `unchanged` observation counter with a stable nonzero last-index timestamp is healthy. Database-managed workers also record refresh outcomes, durations, and the last successful index timestamp; source-observation counters do not advance in that mode. Rising host-budget delays indicate admission pressure, not source failure. A recent successful observation with an old successful-index timestamp can indicate a failed or delayed refresh. Configuration rejection and restart-required drift are separate conditions. Each terminal refresh logs one `refresh finished` record with its registry, trigger, outcome, and duration; source failures remain observation outcomes and superseded refreshes are not failures.

Worker-only processes serve only `/metrics` on their operations listener; `/readyz` returns `404`, and the public listener is not opened. All-role processes include each worker series once on their existing operations `/metrics`. With multiple workers, aggregate per-registry timestamps using `max by (registry)`. The Helm chart can generate opt-in Prometheus Operator alerts for the worker series; see [Alert on metrics](../how-to/operator/reindex-and-monitor.md#alert-on-metrics).

## Keep operations endpoints private

On the public listener, `/readyz` and `/metrics` return `404`. The server exposes no profiling endpoints. Keep the operations listener on a private network or loopback, and do not route it through the public reverse proxy.

## Related documentation

- [Marketplace HTTP API reference](./marketplace-http-api.md)
- [How to reindex and monitor a Marketplace](../how-to/operator/reindex-and-monitor.md)
