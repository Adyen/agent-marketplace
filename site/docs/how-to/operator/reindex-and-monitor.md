# How to reindex and monitor a Marketplace

Refresh registry data on demand and watch the health of a hosted Marketplace.

## Before you reindex

The worker observes each configured registry's remote ref when it starts and then at a stable point in each `refresh.interval` (30 minutes by default). It refreshes a registry only when the observed commit or the configuration changed, and in any case at least once every 24 hours through periodic reconciliation. Use `serve reindex` when you need a refresh now, for example after a configuration change.

Editing the operator configuration file does not require a restart for worker-owned settings. With `management.mode: file`, the worker rereads the file about once per second and applies added, changed, and removed registries and indexing-policy changes. Each runs one refresh under the new settings. A new `refresh.interval` takes effect at each registry's next scheduled observation. An edit that leaves the file invalid is rejected and the last valid configuration keeps running. Changes to the listeners, storage, instance identity, revocations, and other startup-owned fields are never applied while the server runs; the worker logs them as `restart-required config drift detected` and they take effect only after a restart. The [operator configuration reference](../../reference/marketplace-operator-configuration.md#runtime-changes-without-a-restart) lists which fields apply at runtime. After upgrading to the release that introduced canonical indexing generations, every registry reindexes once under its new generation.

`serve reindex` opens the stores, queues one refresh job per registry, and waits for each job to finish. Each requested refresh runs even when the registry's commit and configuration are unchanged; a request that matches an already-active refresh of the same commit and configuration coalesces onto it instead of queueing another job. It processes a job in its own process unless a running worker leases it first, so it may clone the registry itself. Run it where the worker runs, with the same configuration file, credentials, network access, and Git. The API image does not contain Git. For example, in the repository's SQLite Compose setup:

```bash
docker compose exec app /app/agent-marketplace serve reindex --config /app/marketplace.yaml
```

## Upgrade the Go toolchain

Archive digests are computed over gzip output, which changes between Go releases. Until every placeholder archive is stored, a server built with a different Go release than the one that published an archive cannot verify that archive by re-compressing it, and clients see `cannot verify archive digest` for it. To move the server to a newer Go release without that gap:

1. Deploy this release while the Marketplace is still built with Go 1.26.
2. The worker derives and stores the placeholder archive for each stored artifact at startup, and `serve reindex` does the same after it runs.
3. Check the `placeholder archive backfill finished` log line for `unreproducible=0`. An unreproducible archive has no placeholder form, so its clients keep the diagnostic until the resource changes. Keep the server on the Go release that published that archive, or publish a new revision of the resource with changed content.
4. Only then build the server with the newer Go release.

## Reindex one registry

Pass a registry ID or slug:

```bash
agent-marketplace serve reindex shared-agents --config /app/marketplace.yaml
```

## Reindex every registry

```bash
agent-marketplace serve reindex --config /app/marketplace.yaml
```

With `management.mode: file`, this reindexes every registry in the configuration file. With `management.mode: database`, it reindexes the active admin-managed registries and ignores the `registries:` list.

Before it clones anything, `serve reindex` reconciles the stored revocations with the configuration it was given. After processing, it checks that every published artifact has a matching blob. The command exits with an error if any registry fails or the integrity check fails, and gives up after one hour.

A successful reindex prints nothing to the terminal and exits `0`. Its records go to the JSON log file (`~/.agent-marketplace/logs/agent-marketplace.log` by default; see the [logging reference](../../reference/logging.md)), and a run ends with a `reindex complete` record. Typical records for one registry:

```json
{"msg":"reindexing registry","registry":"src-shared"}
{"msg":"refreshed registry","registry":"src-shared","commit":"1f9a3c2…","resources":27}
{"msg":"reindex complete","registries":1}
```

Run with `--debug` to print the same records to standard error as readable text. When the log file cannot be written, for example inside a container without a writable home directory, the process prints a `using stderr fallback` notice and sends the records to standard error instead.

## Check health endpoints

The public listener answers liveness; the operations listener answers readiness and metrics:

```bash
curl -fsS http://<api-host>:8080/healthz
curl -fsS http://<api-host>:9090/readyz
curl -fsS http://<api-host>:9090/metrics
```

Exact output:

```text
{"status":"ok"}
{"status":"ready"}
# HELP agent_marketplace_active_requests Active HTTP requests.
# TYPE agent_marketplace_active_requests gauge
agent_marketplace_active_requests{listener="operations"} 1
...
```

`/readyz` returns `503` when the recorded configuration authority does not match `management.mode`, the stored revocations do not match the process's configuration, the metadata or blob store does not respond, or the instance record is missing from the metadata store. The [health and metrics reference](../../reference/marketplace-health-and-metrics.md) describes each check.

API and all-role processes serve these endpoints as shown. A worker-only process opens only its operations listener and serves `/metrics` there; `/readyz` is `404`, and its public `listen` address is not opened. Do not expose `/readyz` or `/metrics` through the public reverse proxy.

## Watch for problems in the logs

Read the log file or collect it with your container tooling. Alert or investigate when you see:

- `serve failed` with reason `open stores`: the process could not open storage, which includes a failed database migration.
- `config candidate applied` or `config candidate rejected`: an edited operator configuration file was adopted or refused. A rejection keeps the last valid configuration running; `reason` states why and repeats only for distinct content.
- `restart-required config drift detected` or `restart-required config drift cleared`: the file's startup-owned fields (listeners, storage, `instance`, `revocations`, `management`, `admin`, `catalog_projection`, `installation_metrics`, `refresh_concurrency`) diverged from the running values, or matched them again. The `fields` attribute names what changed; restart every API and worker process to apply them.
- `stale generation prevented publication`: a refresh started under settings a newer applied candidate superseded published nothing. The registry is refreshed under the current settings; investigate only if it recurs.
- `source observation`: the worker probed a registry's remote ref. Its `outcome` is `changed`, `unchanged`, or `failed`; repeated `failed` outcomes mean the published index is preserved but possibly stale.
- `refresh requested`: an observation or `serve reindex` queued a refresh. `trigger` is `source-change`, `config-change`, `reconciliation`, or `manual`, and `coalesced` is true when the request joined an already-active refresh instead of queueing another.
- `source observation delayed by host budget` or `refresh delayed by host budget`: per-host upstream limits deferred the work; `overdue` shows how long it has been waiting.
- `refresh finished`: one terminal refresh outcome with `registry`, `trigger`, `outcome` (`succeeded`, `failed`, or `superseded`), and `duration`. Source probe failures remain `source observation` records and are not refresh failures.
- `reindex failed` or `process refresh job failed`: look for the `error` field on reindex failures or `err` on static refresh job failures.
- `managed refresh attempt failed`: the WARN log carries `failure_code` and `cause`. The attempt in `/api/v1/admin/attempts` exposes `failure_code` and `failure_cause`. Revision build and stored archive reuse failures have distinct, sanitized causes.
- `license policy rejected resource` and other records whose `code` attribute starts with `marketplace.policy.`: ingestion policy rejected a resource. See [How to manage ingestion policy](./manage-ingestion-policy.md) for the finding codes.
- `marketplace.ingest.duplicate-resource` in the `code` attribute: two paths in one registry publish the same kind and name; the first wins.
- `marketplace.ingest.invalid-collection` in the `code` attribute: `collection` names the skipped collection. Ingest also skips dependent collections; independent valid content can still publish.
- `resource revision archive digest repaired`: a refresh staged unchanged content under a different archive digest. The stored digest was repaired and the previous artifact stays downloadable, but locks that reference the old digest fail `sync --locked` or `sync --check`. [How to reset and reindex a registry](./reset-and-reindex-a-registry.md) explains how consumers recover.
- `placeholder archive backfill finished`: the startup backfill and `serve reindex` completed. Its `derived`, `present`, `unreproducible`, and `invalid` counts show how many placeholder archives the server now stores.
- `placeholder archives are not reproducible from their stored archives`: these digests have no placeholder form. Keep the Go release that published them, or publish a new revision with changed content, as described in [Upgrade the Go toolchain](#upgrade-the-go-toolchain).
- `stored archives are missing or invalid`: these digests are owned by a revision, but their stored final archive is missing or cannot be decoded. Restore the blob from backup, or [reindex the registry](./reset-and-reindex-a-registry.md).
- `worker configuration authority rejected`: a process opened stores whose recorded authority mode conflicts with its `management.mode`, for example after adoption or a rollback.

## Alert on metrics

Scrape `/metrics` on every worker and API operations listener. The Helm chart's ServiceMonitor scrapes API and worker operations Services when `serviceMonitor.enabled` is set. Its optional Prometheus Operator rules are enabled with `prometheusRule.enabled: true`; the chart README lists their configurable values. The rules cover worker availability and progress, per-registry probe, index, and refresh health, configuration changes, and sustained host-budget delays.

An increasing `unchanged` observation counter with a stable nonzero last-index timestamp is healthy; a `0` last-index timestamp means the registry has been observed but not yet indexed successfully. Database-managed workers record refresh counts, durations, and successful index timestamps even though source-observation counters do not advance. Rising host-budget delays indicate admission limits rather than source failure. A recent successful observation with an old last-index timestamp can indicate a failed or delayed refresh. With multiple workers, aggregate per-registry timestamps using `max by (registry)`. The [health and metrics reference](../../reference/marketplace-health-and-metrics.md#metrics) lists every series and label.

### AgentMarketplaceWorkerDown {#agentmarketplaceworkerdown}

No source-observation series is being scraped from either the API or worker Service. This can mean the worker is down or that the metrics scrape is missing.

**First response:** Check the API and worker operations Services and their `/metrics` endpoints, then inspect worker pod state and logs for startup or listener errors.

### AgentMarketplaceWorkerObservationsStalled {#agentmarketplaceworkerobservationsstalled}

Neither source-observation counters nor refresh counters have increased within the configured window, even though an index timestamp exists. Database-managed refreshes suppress this alert while they continue to advance.

**First response:** Inspect `source observation` and `managed refresh attempt failed` logs and compare the observation, refresh, and index counters. Check whether the worker is waiting on upstream access or host-budget admission; use `serve reindex` when an immediate refresh is needed.

### AgentMarketplaceRegistryProbeFailing {#agentmarketplaceregistryprobefailing}

Repeated source probes for a registry are failing. The last published index remains available, but may be stale.

**First response:** Inspect `source observation` logs for the registry and its error details. Verify network access and credentials for the configured origin; do not treat probe failures as completed refresh failures.

### AgentMarketplaceRegistryObservationStale {#agentmarketplaceregistryobservationstale}

The last successful source observation is older than the configured limit.

**First response:** Check the `source observation` logs and the registry's last successful observation timestamp. Investigate repeated probe failures, connectivity, and host-budget delays.

### AgentMarketplaceRegistryIndexStale {#agentmarketplaceregistryindexstale}

The last successful index is older than the configured limit. The default allows the 24-hour reconciliation plus two hours of margin.

**First response:** Inspect `refresh finished`, `reindex failed`, and `process refresh job failed` logs. Resolve the reported refresh error, then use `serve reindex` if the registry needs an immediate refresh.

### AgentMarketplaceRegistryNeverIndexed {#agentmarketplaceregistryneverindexed}

The registry has been observed by a worker, but no successful index timestamp has been recorded.

**First response:** Inspect `reindex failed` and `process refresh job failed` logs and verify the registry's configuration and source access. Reindex after correcting the reported problem.

### AgentMarketplaceRefreshFailures {#agentmarketplacerefreshfailures}

One or more refreshes with the indicated trigger failed. Superseded refreshes and source probe failures are not counted as refresh failures.

**First response:** Inspect `refresh finished`, `reindex failed`, or `managed refresh attempt failed` logs for the cause. A superseded refresh is expected to be retried under the current settings.

### AgentMarketplaceRegistryRefreshFailing {#agentmarketplaceregistryrefreshfailing}

The indicated registry has reached the configured number of consecutive refresh failures. The last published index remains available while refreshes fail. A successful refresh resets the gauge; a superseded refresh does not increase it.

**First response:** Inspect `refresh finished` and `managed refresh attempt failed` logs for the registry. Resolve the refresh error, then confirm that `agent_marketplace_registry_consecutive_refresh_failures` returns below the configured threshold.

### AgentMarketplaceConfigCandidateRejected {#agentmarketplaceconfigcandidaterejected}

A runtime configuration candidate was rejected or failed to apply; the last valid configuration remains active.

**First response:** Inspect the `config candidate rejected` log and its `reason`, correct the operator configuration file, and confirm that a subsequent candidate is applied.

### AgentMarketplaceConfigRestartRequired {#agentmarketplaceconfigrestartrequired}

Startup-owned configuration has drifted from the values used by running processes.

**First response:** Inspect `restart-required config drift detected` and its `fields` attribute, then restart every API and worker process to apply those changes.

### AgentMarketplaceHostBudgetDelaysSustained {#agentmarketplacehostbudgetdelayssustained}

Host-budget admission has delayed work for the indicated operation over a sustained period. These delays indicate admission pressure, not a source or refresh failure.

**First response:** Inspect `source observation delayed by host budget` and `refresh delayed by host budget` logs and their `overdue` values. Review the per-host budget and upstream response time before changing scrape or refresh intervals.

## Related documentation

- [How to reset and reindex a registry](./reset-and-reindex-a-registry.md)
- [Marketplace health and metrics reference](../../reference/marketplace-health-and-metrics.md)
