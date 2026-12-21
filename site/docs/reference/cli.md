# Command-line reference

This page lists every `agent-marketplace` command, its flags, defaults, output, and exit status. Use it when you need the exact behavior of a command. If you are new to the tool, start with the [quick start](../quick-start.md).

The `agent-marketplace` command reads your layered configuration (including local files named by each layer's `include` field), finds the resources in each configured registry, and writes them into the folders each [harness](../glossary.md#harness) reads. The docs call that last step materialization.

For configuration fields, include syntax, and precedence, see the [configuration reference](configuration.md).

## Command syntax

```text
agent-marketplace [global flags]
agent-marketplace <command> [arguments] [flags]
```

Running `agent-marketplace` with no command starts the terminal UI when standard input is a terminal. Otherwise it prints help. Setting `AGENT_MARKETPLACE_NO_TUI` to any non-empty value also makes a bare invocation print help.

Consumer operations require exact `apiVersion: agent-marketplace/v4` in every existing root, including organization and personal-local. Included fragments may omit the field or declare exact v4. Missing root versions fail with `v4.api-version-required`; unsupported or invalid explicit values fail with `v4.api-version`, identifying the authored file and `apiVersion` field. No consumer operation falls back to a legacy reader, and neither CLI startup nor the TUI offers conversion. There is no shipped `migrate` command. [Convert with an older released migrator before upgrading](../how-to/migrate-configuration.md); organization configuration must be converted externally.

Every command checks all the config files and includes it needs, including for ad hoc `--from` operations, before it downloads anything or writes config, locks, or harness files. If an earlier command was interrupted mid-write, read-only commands report `dependency.recovery-required` and do not replay it. Commands that can recover may finish that earlier write first, which changes the files it recorded, but start no new work on unsupported input. Apart from that recovery, a refused command leaves existing files and their metadata untouched and creates no missing config file or lock; it may still write logs. Commands that don't use consumer config, such as `serve`, help, and completion, need no config file.

## Global flags

Every command accepts these flags.

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--debug` | boolean | no | `false` | Enables debug logging and mirrors logs to standard error. |
| `--diagnostic` | boolean | no | `false` | Captures a diagnostic telemetry payload for this invocation so you can review it before it is sent. Capture needs the effective telemetry level `detailed`; at other levels it is turned off. See the [telemetry reference](telemetry.md#diagnostic-payloads). |
| `-h`, `--help` | boolean | no | `false` | Prints help for the selected command. |
| `--version` | boolean | no | `false` | Prints the CLI version. This flag belongs to the root command only. |

## Resource kinds

Flags named `--kind` accept these values unless a command says otherwise:

| Value | Resource |
|---|---|
| `skill` | Agent skill |
| `command` | Harness command |
| `subagent` | Subagent definition |
| `hook` | Harness hook |
| `mcp` | MCP server definition |
| `plugin` | Plugin package |
| `collection` | Named group of resources. `list`, `search`, and `remove` accept it as a `--kind` value; `install` takes a collection by name. |

When `install` or `remove` gets a name that more than one resource kind uses, `--kind` selects the one you mean.

## Configuration scopes

`install`, `remove`, and `deinit` use these scope names:

| Scope | Configuration file | Where output goes |
|---|---|---|
| `repo` | `<repo>/.agents/config.yaml` | The repository |
| `user` | `~/.agents/config.yaml` | Your machine (home directory) |
| `local` | `<repo>/.agents/config.local.yaml` | The repository, personal to your checkout |

Installing a resource defaults to `user`, and registering a Marketplace endpoint also defaults to `user`. When you remove a named resource without `--scope`, the command picks the scope from the selection it finds. `remove --from` defaults to `repo`, and `deinit` defaults to `user`.

## Hook review

When `install`, `remove`, `update`, or `sync` changes owned hook entries, it prints a **Hook changes** listing with the target, scope, file, event, matcher, and exact before and after command or prompt. Review this listing before using the hooks. Unchanged runs print no hook review.

These commands also show materialization warnings, including lossy translation warnings. Warnings keep their diagnostic codes and do not make a successful operation fail. If an operation publishes a hook but another resource fails, its completed hook changes remain visible alongside the failure.

## `init`

Creates a minimal v4 user config (`~/.agents/config.yaml`) with an explicit harness list. It adds no sources or resources. If a valid user file already exists, `init` leaves it unchanged and prints `User personal config already initialized.` Existing unsupported roots or fragments produce the path-specific format refusal instead of being treated as initialized or overwritten. CLI and TUI edits use the v4 source/resource model.

```text
agent-marketplace init [flags]
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--harnesses` | comma-separated strings | without a terminal | none | Target harnesses. Accepted values: `claude`, `codex`, `cursor`, `devin`, `factory`, `gemini`, and `windsurf`. |

Without `--harnesses`, `init` detects installed harnesses, prints `Detected harnesses: ...`, and asks `Use these? [Y/n/e to edit]:`. Without a terminal, `--harnesses` is required. When `init` creates the file interactively, it also asks `Enable basic telemetry? [Y/n]:`, unless organization policy already sets the telemetry level.

A new file produces this output:

```text
Initialized user personal config: <home>/.agents/config.yaml
```

## `list`

Lists the resources found in your configured registries, or in one ad hoc registry. It does not edit configuration. A target harness set is optional here; without one, `list` prints a warning to standard error and continues.

```text
agent-marketplace list [flags]
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--kind` | string | no | all kinds | Filters by `skill`, `command`, `subagent`, `hook`, `mcp`, `plugin`, or `collection`. |
| `--from` | string | no | configured registries | Reads an ad hoc Git URL, GitHub web URL, or GitLab web URL without writing it to configuration. Web URLs fall back to HTTPS as for `install --from`. |
| `--ref` | string | no | inferred or registry default | Selects a branch, tag, or commit for `--from`. Requires `--from`. |
| `--path` | string | no | inferred or registry root | Selects a subdirectory for `--from`. Requires `--from`. |

The table columns are `REGISTRY`, `KIND`, `NAME`, `TAGS (metadata)`, `STATUS`, and a final relationship column. For configured registries it is `VIA`, showing collection provenance and, for selected resources with recorded requirement provenance, `requires <kind>:<name>` provenance; a resource with both shows both. That provenance covers any selected resource another selected resource requires, whether it was selected directly, through a collection, or transitively; only the transitively selected ones are also reported as implied in `install` summaries. With `--from` it is `REQUIRES`, listing the resource's declared prerequisites as `<kind>:<name>` pairs in declaration order; resources with no valid declarations leave the cell empty, and browse still writes no configuration, locks, or output. Resources from configured registries have status `available`, `enabled`, or `required (org)`. A resource that failed validation has status `malformed: <reason>`. Valid ad hoc resources have status `available`, and ones that fail validation show `malformed: <reason>`.

Configured and available adapter resources appear in the same table, one row per resource with the adapter's scoped kind (such as `herdr-app.mod`), its configured source in the `REGISTRY` column, and status `enabled` when selected or `available` otherwise.

When configured output is out of sync, the command appends a summary like this:

```text
3 resources out of sync — run 'agent-marketplace sync'
```

When a selected [Marketplace](../glossary.md#marketplace) pin cannot be resolved from verified local cache evidence, `list` cannot compute drift and instead prints the following line, with no out-of-sync count:

```text
Sync state unknown: Marketplace cache evidence missing — run 'agent-marketplace sync'
```

## `inspect`

Inspects a configured plugin package without installing it or changing files.

```text
agent-marketplace inspect plugin/<name> [flags]
```

## `export`

Writes a locked plugin as an Agent Plugins 1.0.0 package. The plugin must be locked. If the package would lose any member, field, or file, export lists the losses, fails with `plugin.export.loss`, and writes nothing. It never drops a security restriction: an explicitly disabled MCP server, skill permissions, or skill triggers that forbid model invocation.

```text
agent-marketplace export plugin/<name> --format agent-plugin --out <dir> [flags]
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--format` | string | yes | | Package format to write. Only `agent-plugin` is supported. |
| `--out` | path | yes | | Absent or empty directory to write the package into. |
| `--allow-loss` | bool | no | `false` | Omits and lists content the format cannot represent, except security restrictions. |

## `search`

Searches hosted [Marketplace](../glossary.md#marketplace) endpoints. It does not edit configuration. An empty query returns the endpoint's default result page.

```text
agent-marketplace search [query] [flags]
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--marketplace` | alias, URL, or `all` | no | all configured | Searches one configured alias, one configured or ad hoc HTTP(S) endpoint, or every configured endpoint. |
| `--kind` | string | no | all kinds | Filters by `skill`, `command`, `subagent`, `hook`, `mcp`, `collection`, or `plugin`. |
| `--output` | string | no | `table` | `table` or `json`. JSON includes successful results and per-endpoint errors. |
| `--limit` | non-negative integer | no | server default `100` | Maximum results after combining endpoint responses. |
| `--offset` | non-negative integer | no | `0` | Result offset after combining endpoint responses. |

Table output has `MARKETPLACE`, `SOURCE`, `KIND`, `NAME`, and `DESCRIPTION` columns. Endpoints that advertise adapter support also return adapters (kind `adapter`) and their scoped resources by default; scoped kinds print in the dot form `<adapter-id>.<local-kind>` (for example `example-app.mod`). Results are ordered by relevance, but the scores are not printed. When you search several endpoints, each failed endpoint prints `warning: <marketplace>: <error>` and appears under `errors` in JSON. The command fails only when no endpoint returned results and at least one endpoint reported an error. When you select a single endpoint with `--marketplace` and it fails, the command returns that error.

## `install`

Adds selections to one writable config layer, then syncs harness output.

You can select a named resource from a configured Git or directory source, or from `--from <registry>` with optional `--ref` and `--path`. An ad hoc registry becomes a named v4 `git` or `directory` source. A relative directory stays relative in repository and personal-local configs, so committed sources keep working on other machines. Installing every resource from an ad hoc registry declares the source with an `all: true` resource group. Named, bulk, tag, and ad-hoc installs use v4 edits. Unsupported roots or fragments refuse before acquisition or new writes; a valid destination cannot bypass another required invalid layer. See [configuration requirements and current limits](../explanation/user-journeys.md#before-following-a-journey).

```text
agent-marketplace install <resource-name>... [flags]
agent-marketplace install <collection-name> [flags]
agent-marketplace install <marketplace-endpoint> [--scope user|repo|local]
agent-marketplace install <marketplace-locator> [flags]
agent-marketplace install --marketplace <alias-or-url> <resource-locator> [flags]
agent-marketplace install --tag <tag> [flags]
agent-marketplace install --all [flags]
agent-marketplace install --from <registry> [<resource-name>...] [flags]
```

`install` accepts several resource names in one command, resolved from the configured registries or from a single `--from` source:

```text
agent-marketplace install frontend-design review
agent-marketplace install --from https://github.com/example/resources.git frontend-design review
```

The shared `--scope`, `--kind`, `--ref`, and `--path` options apply to every name. A repeated name is installed once, in the order you first gave it. If a requested name is missing, malformed, ambiguous, or not allowed in the target scope, the command fails before writing configuration, acquisition lock, or materialization changes. Marketplace endpoint registration and locators remain single-resource operations and cannot be combined with other names.

Marketplace [locators](../glossary.md#locator) have one of these forms, and scoped adapter resources additionally accept a short selector:

```text
alias:registry/kind/name[@sha256:<64 lowercase hex>]
https://host/r/registry/kind/name[/revisions/sha256:<64 lowercase hex>]
<adapter-id>.<local-kind>/<name>
```

The short selector (for example `example-app.mod/sample`) selects a scoped adapter resource in user scope only; `--scope repo` or `--scope local`, `--as`, and `--kind` are refused for it. When the same scoped resource is offered by several configured Marketplaces, the command refuses and asks for a full `registry/kind/name` locator — an alias locator or URL, optionally carrying an exact `sha256:` revision. For an admitted and available adapter, install verifies the resource, prompts for interactive trust when the adapter is not yet trusted for the current root, writes exact config and lock entries, enables only that adapter, and syncs; no coding-agent harness is required. `--yes` and piped input never grant adapter trust; without a terminal the install proceeds only for an already enabled adapter whose exact current binding is trusted, and declining trust leaves trust, configuration, locks, and installed files unchanged.

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--scope` | string | no | `user` | Configuration layer: `user`, `repo`, or `local`. |
| `--kind` | string | no | `skill` where a kind is needed | Selects `skill`, `command`, `subagent`, `hook`, `mcp`, or `plugin`, and disambiguates a named registry resource. |
| `--tag` | string | no | none | Installs registry resources whose metadata contains the tag. Without `--kind`, at least one skill must carry the tag. Supports `user` (default), `repo`, and `local` scope. Cannot be combined with a resource name, `--all`, `--from`, or a Marketplace locator. |
| `--all` | boolean | no | `false` | Installs every discovered registry resource, or only those of `--kind` when you give it. Supports `user` (default), `repo`, and `local` scope. |
| `--registry` | string | no | all configured registries | Limits `--all` to one configured registry. Requires `--all`. Matches the URL the way `update` and `lock` do, so a `.git` suffix or a trailing slash makes no difference, and looks in every config layer. The same source declared in several layers counts as one. If the URL names entries with different refs or paths, the command refuses and lists them. |
| `--from` | string | no | configured registries | Installs directly from an ad hoc Git URL, GitHub web URL, or GitLab web URL. Without a resource name, installs the whole registry. A web URL is fetched over SSH, or over HTTPS when SSH cannot reach it and HTTPS can, as for a public repository on a machine without an SSH key; a warning names both URLs. If the configuration already records either form of the repository, install reuses it. |
| `--ref` | string | no | inferred or registry default | Selects a branch, tag, or commit for `--from`. Requires `--from`. |
| `--path` | string | no | inferred or registry root | Selects a subdirectory for `--from`. Requires `--from`. |
| `--marketplace` | alias or endpoint URL | no | locator prefix | Resolves a Marketplace resource locator against the selected endpoint. Valid only for one Marketplace resource. |
| `--as` | safe local name | no | resource name | Installs the resource under a different local name while keeping its Marketplace coordinate. |
| `--accept-risk` | boolean | no | `false` | Accepts security findings for the verified revision. |
| `--yes` | boolean | no | `false` | Same as `--accept-risk`, for automation. |
| `-v`, `--verbose` | boolean | no | `false` | Shows every collection member and the technical Marketplace preview: revisions, digests, acquisition details, and provenance (where the artifact came from). |

Bulk installs use the selected scope's configuration, acquisition lock, and
output roots, just like named installs:

```bash
agent-marketplace install --tag security --scope user
agent-marketplace install --all --scope local
```

User scope cannot copy a repository-relative directory source into the user
configuration; use an absolute directory path or a Git source instead.

`--as`, `--accept-risk`, and `--yes` work only with a single Marketplace resource. With `--marketplace <url>`, pass the full resource URL as the locator. In the current release, a short `registry/kind/name` locator combined with an endpoint URL fails with an `invalid browser locator` error, so the full URL or an alias is required. If you pass a GitHub or GitLab web URL that names a branch or tag as the resource name, the command stops and tells you to use `--from` instead.

Registering a Marketplace endpoint checks the endpoint's well-known identity and canonical URL, then prints `Added Marketplace <url> to <config path>`, or `Marketplace <url> is already configured in <config path>` when the same identity is already present in that scope or a broader one. In a v4 configuration, registering the endpoint adds a named `marketplace` source for it. Installing a resource from that endpoint adds an exact request to the source's `resources` group and records the verified revision in the lockfile of the same layer.

A Marketplace install resolves and verifies the exact artifact before it changes any config. The default output summarizes the source, security findings, capabilities, and up to ten collection members. `--verbose` shows all members, the digest, license, provenance, and acquisition mode. Rejected and revoked resources cannot be installed.

When the verified artifact has security findings and standard input is a terminal, the command prints the preview and asks `Install despite these risks? [y/N]:`. Accepting installs the exact prepared revision. Without a terminal, pass `--accept-risk` or `--yes` to accept the findings for that one invocation. Capabilities are shown, but on their own they never require consent.

Guided adapter-resource installs do not show the package-risk prompt. If an eligible resource has findings that require acceptance, rerun with `--accept-risk`. This accepts package risk only. If the adapter still needs trust, confirm it separately in a terminal.

A successful Marketplace install prints a short confirmation:

```text
✓ Installed frontend-design
✓ Installed coderabbit-skills · 3 skills
```

Installs from configured Git or directory registries say where the selection went: `in this repo`, `user-wide`, or `locally`. For example, `Installed frontend-design in this repo` or `Installed collection web-development in this repo`. The line lists only resources that the resulting configuration selects. A tag or bundle install keeps any existing exclusion and names the resources it left out, for example `Not installed: review; the effective configuration does not select it (for example, an exclusion wins). Install by name to select explicitly`. Installing a resource by name clears its exclusion. Missing prerequisites are reported as warnings; by default `install` does not install them for you. With `requires.expand: true`, resolution instead selects configured, resolvable prerequisites transitively — see [Requirement expansion](./resource-prerequisites.md#requirement-expansion). After its summary, `install` prints `also selected <kind> "<name>" (required by <kind> "<name>")` for each prerequisite selected transitively from the requested resources or collection members, deduplicated to one line per prerequisite; prerequisites that are already directly selected are not called implied. With expansion disabled the same reachable prerequisites print as `would also select` advisory lines instead, and the preview resources are neither selected nor written. A prerequisite with no eligible candidate keeps only its unmet warning.

For configured Git registries, discovery uses the exact locked inventory of every layer that already has a valid lock. A registry can bootstrap from its branch or tag only when its own configuration layer has no lock. A missing lock in one layer does not make content that appeared after another layer's lock installable.

## `remove`

Removes an explicit selection, or records an exclusion when the resource was selected some other way (for example, by a collection or a registry default). It then syncs output. Required organization resources cannot be removed or excluded. With `requires.expand` enabled, removing an optional resource that a still-selected resource requires also succeeds: the direct selection is dropped, an explicit exclusion is recorded, and the requiring resource keeps its selection and reports the unmet prerequisite — removal never cascades to it.

With expansion enabled, named Git or directory removal writes an exclusion immediately if a still-selected resource requires the target. Otherwise, a source-qualified removal drops a matching direct include first; a collection may keep the resource installed until a second removal excludes it.

For hosted Marketplace pins, removing a direct resource clears its direct selection but keeps it if a collection still includes it. Removing a collection clears that collection and removes the members no longer kept by anything else. You can remove a resource installed with `--as` by either its local name or its canonical Marketplace name. A name that matches more than one direct pin is refused. If a writable direct pin and another explicit selection from a different source share a kind and name in the same scope, `remove` refuses and suggests `--from <endpoint-url>` for the pin. Removing a named resource from a configured Marketplace endpoint with `--from <endpoint-url>` honors `--kind` and `--scope` (default `repo`, because an omitted scope is not inferred on that path) and refuses `--ref` and `--path`.

A named Marketplace selection is removable even when its layer has no acquisition lock or its lock holds no record for the selection — for example because the resource was removed from the Marketplace before it was ever locked. The removal edit changes only the configuration and makes no Marketplace request for the removed selection. It then syncs the remaining selections, which can update the lock and installed files. Required selections and unsupported or invalid configuration roots keep their refusals.

For optional organization Marketplace resources, `remove <name>` writes an exact exclusion in the user configuration, including when a collection provides the resource. An omitted scope defaults to `user`; `--scope user` also works with `--from <endpoint-url>`. Repo/local scope cannot exclude machine-wide organization resources. The organization collection stays selected and its other members stay installed. Removing the organization collection itself remains unsupported; exclude its optional members individually instead. Required organization content ignores these exclusions.

Named removals, collection-member exclusions, removals of bulk/tag-selected resources, and ad-hoc removals use the v4 editor and preserve unrelated selections and scopes. Included-fragment ownership and required-resource policy still apply. Hosted sources retain their supported explicit-selection and lock rules; unsupported hosted options still refuse. See [configuration requirements and current limits](../explanation/user-journeys.md#before-following-a-journey).

Removal from a shared native hook aggregate requires ownership proof for an
active entry that would no longer be selected. A teammate's committed hook, an
identical handwritten entry, or missing or damaged ownership state can therefore
cause `hook.remove-unowned`.
The command refuses before changing configuration, acquisition locks or hook
files and names the native file where the hook remains active. Review that file
and deliberately remove the hook, or explicitly repair ownership before retrying.
Matching commands do not authorize automatic deletion. An entry still selected
by another hook does not block removing one contributor.
File-based hook targets, such as OpenCode, retain their ordinary file-ownership
and removal rules.

```text
agent-marketplace remove <resource-name> [flags]
agent-marketplace remove --from <registry> [<resource-name>] [flags]
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--scope` | string | no | inferred for a name; `repo` with `--from` | Configuration layer: `repo`, `user`, or `local`. Choosing a scope leaves selections in other scopes unchanged. |
| `--kind` | string | no | inferred | Selects `skill`, `command`, `subagent`, `hook`, `mcp`, `plugin`, or `collection` when a name is ambiguous. |
| `--from` | string | no | configured registries | Targets an ad hoc registry entry, or a configured Marketplace endpoint URL for a named resource. Without a resource name, removes or excludes the whole registry entry for the selected scope. |
| `--ref` | string | no | none | Narrows the Git or directory entry selected by `--from`. Requires `--from`. |
| `--path` | string | no | none | Narrows the Git or directory entry selected by `--from`. Requires `--from`. |

The output says what happened:

```text
Removed frontend-design
Removed collection web-development
Excluded frontend-design (provided by web-development)
Removed registry entry https://github.com/example/resources.git
Excluded all resources from https://github.com/example/resources.git (local scope)
```

When the command chose the user config on its own, it adds a line such as `(excluded in /home/me/.agents/config.yaml — applies across all repos)`.

## `lock`

Resolves remote Git requirements to exact commits and verified source manifests, and writes them to the [lockfile](../glossary.md#lockfile) owned by each config layer. With the default `all` scope it writes the user, repository, and personal-local locks. It writes the organization lock only when you select `--scope organization`.

```text
agent-marketplace lock [resource ...] [flags]
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--scope` | string | no | `all` | Lock scope: `user`, `repo`, `local`, `all`, or `organization`. With `--check`, `all` also checks the organization lock. |
| `--check` | boolean | no | `false` | Reports whether the selected locks would change, without writing. A needed change returns exit status 1 with `lock.change-required` (or `lock.version-upgrade-required` for a v1 lock). |
| `--upgrade` | boolean | no | `false` | Refreshes all or targeted Git resolutions to the current commit of their refs. |
| `--registry` | string | conditionally | none | Targets one configured Git registry during `--upgrade`. |
| `--ref` | string | no | none | Narrows `--registry` to a declared ref. |
| `--path` | string | no | none | Narrows `--registry` to a locked source root. |
| `--kind` | string | conditionally | none | Resource kind for named `--registry` upgrade targets. |

Resource names and the targeting flags (`--registry`, `--ref`, `--path`, `--kind`) require `--upgrade`. Names, `--ref`, `--path`, and `--kind` also require `--registry`, and names require `--kind`. Upgrading one resource upgrades its whole Git source, because the commit is the smallest unit the CLI fetches.

On success the command prints `Locks: <n> changed`.

`lock --check` reads the existing config, lock, and exact snapshot files. It does not recover pending transactions, contact remotes, or fill the cache. A fresh lock whose exact snapshot is missing from a cold cache reports `lock.snapshot-unavailable`. A stale or missing lock reports the needed change without fetching it. A writing run holds the shared exact-cache lease from before its first snapshot fetch or check until the config and lock are published, so `gc` cannot delete a new snapshot before the published lock references it.

When configuration and lock validation succeed, `lock --check` reports every selected writable scope with an unrecorded resource-free Marketplace endpoint registration in one run. Each `lock.change-required` diagnostic names its scope, lock path, and endpoints, in user, repository, then personal-local order. An explicit `--scope` limits these registration diagnostics to that scope; checks still acquire nothing and write nothing.

The lockfile paths are `/etc/agent-marketplace/lock.yaml`, `~/.agents/lock.yaml`, `.agents/lock.yaml`, and `.agents/lock.local.yaml`. Commit the repository lock and keep the personal-local lock out of Git. Some organizations never deploy an organization lock, and the CLI supports that permanently. In that case online commands may fetch organization Git sources from their current ref, or resolve explicit Marketplace requests into a verified lock held only in memory, but they never create the organization lock. Offline Marketplace resolution needs a deployed lock. A present organization lock is exact: if it is malformed, untrusted, or mismatched, commands refuse to continue and change nothing. `lock --scope organization` is the one exception for a mismatch. It reconciles the lock, re-resolving only the Git entries whose source or ref changed while keeping the rest at their locked commits. Plain directory registries are read live and never appear in these locks.

## `sync`

Resolves the selected resources from exact Git snapshots and brings native harness output in line with configuration. When the organization layer has no lock, its requirements are fetched from their current refs.

```text
agent-marketplace sync [flags]
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--check` | boolean | no | `false` | Computes lock and output [drift](../glossary.md#drift) without fixing either. Returns exit status 1 when anything is out of sync. |
| `--locked` | boolean | no | `false` | Requires fresh lockfiles and forbids config or lock writes. |
| `--offline` | boolean | no | `false` | Uses only trusted local Git and Marketplace caches and never contacts a remote endpoint; lock behavior is the same as `--locked`. Cached revocation data may be stale. |
| `--allow-revoked` | exact Marketplace revision; repeatable | no | none | Allows one revoked pin for this run: `marketplace/registry/kind/name@sha256:<64 lowercase hex>`. Cannot be combined with `--check`. |
| `--no-backup` | boolean | no | `false` | Skips the configured pre-sync backup of machine-scope harness directories and the `agents-config` user configuration archive. The mandatory safety backups of shared configuration files still happen. |
| `--strict` | boolean | no | `false` | Fails on unresolved selections ("selected but not found", "found but failed to load") and on unmet prerequisites. |
| `--prune-stale` | boolean | no | `false` | After catalogs load successfully, removes direct, non-required selections that no longer exist from configuration, then syncs again. Cannot be combined with `--locked` or `--offline`. |
| `-v`, `--verbose` | boolean | no | `false` | Prints affected files per target and malformed-resource details instead of only the summary. |

A normal sync prints counts for installed, removed, malformed, and failed resources:

```text
Installed 3  Removed 1  Malformed 0  Errors 0
```

The counts are colored on a terminal; `NO_COLOR`, `CLICOLOR=0`, or `TERM=dumb` turns color off.

If `~/.agents/config.yaml` does not exist, a plain `sync` creates it the way `agent-marketplace init --harnesses factory,windsurf` would: a v4 config with only `apiVersion` and `harnesses: [factory, windsurf]`. Creation first validates every required root/include tree and cannot bypass unsupported input. This step does not overwrite an existing user config; sync still validates it. `--check`, `--locked`, and `--offline` skip first-run creation.

With `--check`, an in-sync result prints no verdict and returns exit status 0. Drift prints a summary such as `sync: 2 out of sync (1 missing, 1 orphaned)`, lists the planned changes, and returns exit status 1. Materialization and configuration errors also return exit status 1, including a dry-run materialization failure, which is printed as an `error:` line alongside the run's warnings. Warning-severity materialization diagnostics are printed as `warning:` lines and do not affect the exit status. `--check` writes nothing: not config, locks, transaction state, or harness output. It does not recover pending transactions or fetch a cold exact snapshot, and it reports `lock.snapshot-unavailable` when snapshot files it needs are missing.

A hard configuration, registry-load, or resolution error stops `--check` before it predicts output changes. It reports the refusal without treating an unloadable registry's installed hooks as deselected or counting them as drift. Warning-only checks still report genuine pending changes.

For enabled adapters, `--check` reads exact locked snapshots for Git sources and the current contained bytes for local-directory sources. Missing trust is a warning; a trusted adapter with pending changes reports `target.place.out-of-sync` and exits nonzero. The check does not write trust receipts, publish resources, or run host commands.

Mutating `sync` runs each declared initial-load check after all trusted adapter resources have committed successfully. Checks run locally from the approved target root, including during cached or offline sync; offline mode prohibits CLI fetching, not local checks. A failed check leaves installed files in place, reports a warning, and is retried by a later sync until it passes. A recorded pass is skipped for the same package generation. Read-only commands, including `sync --check`, never run host checks.

For an enabled, locally approved Git-backed target, `sync` also deselects installed packages omitted from the complete deployed pin set when the deployed config and lock reads can be fenced and no Marketplace exclusions are active. It prunes only unchanged files with proven ownership and parent identity, and only unchanged proven-owned entries in profile-declared aggregate files; edited or unmanaged aggregate entries and unkeyed lists stay byte-for-byte. Edited files under a proven parent are preserved and ceded from ownership; missing files under a proven parent are ceded. If parent identity cannot be proven, sync refuses the deselection without changing ownership or files. Ceded paths are reported with `target.place.ceded`. If the target is disabled or unapproved, or the selected view is filtered, overlaid, transient, excluded, or otherwise unavailable, sync remains upsert-only. `sync --check` reports the pending deselection as drift without changing files or ownership. Place deselection never edits config or lock pins.

For an enabled, locally approved target, mutating `sync` delivers hosted Marketplace packages of `deliver: register` kinds through the profile's declared host commands instead of writing files. Before each `inventory`, `register`, or `unregister` call, sync re-verifies the approved host executable's canonical path and SHA-256 digest and passes literal argv elements with no shell. Install and upgrade transitions journal the exact previous and desired generation paths before invoking the host command and commit durable ownership only after live inventory reports the exact desired `(id, path)` pair. An unregister transition commits removal only after live inventory confirms the registration ID is absent. A path under the package-generation store never proves ownership by itself, and an unowned same-ID registration is preserved untouched. An unexpected live path stops the transition and keeps the journal pending as `target.register.unexpected-inventory-path`. It is not retried or rolled back. Deselecting a register package unregisters only when the target stays enabled and approved and live inventory exactly matches the recorded owned path; disabling the target, removing the profile, or losing approval never unregisters. `sync --check` reports register drift from recorded ownership and planned selections without running host commands. Both `sync` and `sync --check` refuse an approved register package selected directly from Git or a local directory.

On a fresh machine without an Agent Marketplace state directory, `sync` can still install configured harness resources. It reports untrusted adapters as `pending-trust`. A symlinked or group/world-writable state directory still fails closed. If an unowned file blocks an adapter resource, `sync` skips that resource as a whole, leaves the file untouched, and places clean siblings. It does not treat other ownership or integrity errors as skippable collisions.

If an earlier write or register transition was interrupted and left a dependency transaction pending, `sync --locked`, `sync --offline`, `sync --check`, `lock --check`, `gc --dry-run`, `list`, and `status` fail with `dependency.recovery-required` before reading configuration or registries. They leave config, locks, recovery records, and permissions unchanged. A plain `sync` or `lock` (without those flags) attempts recovery before continuing. The failed command can be retried after recovery succeeds; blocked recovery leaves it incomplete. A missing transaction-state directory needs no recovery, and these commands do not create it.

## `update`

Moves the selected Git locks to the current commit of their refs and syncs enabled resources. Without targeting flags it updates all writable scopes.

```text
agent-marketplace update [resource ...] [flags]
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--bump` | boolean | no | `false` | Rewrites eligible refs in v4 `sources:` to newer matching tags before updating locks. A ref that an included config file declares is reported and left unchanged. A full commit ID is never rewritten. |
| `--dry-run` | boolean | no | `false` | Previews the update without applying it: publishes no configuration, lock, or harness change, creates no missing writable root or lock, and preserves installed bytes, modes, and modification times. Uses the same candidate selection, scope, targeting, ref-bump eligibility, and policy checks as an applying update. Exits 0 with or without changes available; exits nonzero on invalid input or preparation failures. A pending dependency transaction is refused with `dependency.recovery-required`, not replayed. |
| `--include-diff` | boolean | no | `false` | Adds normalized resource content diffs to the report. With `--dry-run` the diffs are proposed; without it, the update applies its prepared candidates without prompting and reports their diffs as applied. Explicit diff output can disclose sensitive values authored in resources (instruction bodies, hook commands, resource configuration) and is not a secret scanner or a security finding; authored environment-variable references are shown as written and never resolved against your local environment. |
| `--scope` | string | no | `all` | Update scope: `user`, `repo`, `local`, or `all`. `organization` is refused. |
| `--registry` | string | no | none | Targets one configured Git registry. |
| `--ref` | string | no | none | Narrows `--registry` to a declared ref. |
| `--path` | string | no | none | Narrows `--registry` to a locked source root. |
| `--kind` | string | conditionally | none | Resource kind for named registry targets. |
| `-v`, `--verbose` | boolean | no | `false` | Lists individual organization-managed Marketplace pins. |

Resource names, `--ref`, `--path`, and `--kind` require `--registry`, and names require `--kind`.

The first line counts the configured registry entries, Git or local directory, whether or not their revision changed. With `--bump`, it also reports how many refs were rewritten and names any ref it left alone because an included config file declares it. The command checks writable Marketplace mirror pins for newer usable revisions. It does not check or rewrite organization-managed pins. By default the output counts those pins on one line, and `--verbose` lists each one. Other skipped pins still show their reason. Marketplace values are printed quoted:

```text
Configured registry entries: 2, refs bumped: 1
Marketplace pins updated: 1
Organization-managed Marketplace pins: 15 (not checked for newer revisions; pins unchanged)
Use `agent-marketplace update --verbose` to list organization-managed pins.
Marketplace "https://marketplace.example.com" "source"/"skill"/"review": updated "sha256:..." -> "sha256:..."
```

`--dry-run` summarizes the same decisions as a preview: proposed acquisition-lock changes, the additions, modifications, removals, and source changes in the effective selected-resource set (including collections and their affected members) with scope, source, kind, name, and old/candidate revision identities, and live local or intentionally unlocked organization sources that have no historical locked comparison. It states that no updates were applied and that the preview does not enumerate every subsequent materialization change. With `--include-diff`, definitions are rendered as normalized review content — readable but not the original authored files and not an applicable patch — and supporting files are compared as exact text, binary metadata, or mode-only changes. A recorded baseline that cannot be loaded refuses the comparison instead of being substituted with empty or installed content. If a Marketplace resource is missing but its pinned revision is still usable, the preview warns and exits `0` when there are no other errors. If the pinned revision is unusable, the preview still reports eligible changes, gives the remove-and-install remedy, and exits `1`. Neither outcome writes changes. If dependency publication succeeds but harness synchronization fails, the report names that phase boundary instead of claiming full application or a rollback.

A preview still performs the same online acquisition work as an applying update, so it may populate the disposable registry cache (`~/.cache/agent-marketplace`) and use private temporary staging. It preserves configuration, locks, installed resources, ownership state, backups, and inventory; ordinary operational logging remains enabled. Each invocation is independent: a preview does not reserve candidates or commit any prepared state, and a later applying update prepares and validates its own candidates against the then-current upstream and configuration state.

```text
Dry run: no updates were applied.
Proposed acquisition-lock changes:
  repo "https://git.example.com/team.git" (ref "main"): "sha1:<old>" -> "sha1:<new>"
Proposed selected-resource changes:
  repo skill "vm-lifecycle" from "https://git.example.com/team.git" (ref "main"): modified; definition changed; "sha1:<old>" -> "sha1:<new>"
This preview does not enumerate every subsequent materialization change.
```


## `status`

Reports the effective configuration, selected resources, target harnesses, output roots, registry refs, cache freshness, source layers, drift, exclusions, collisions, unmet requirements, and errors. It only reads; it never changes output.

```text
agent-marketplace status
```

| Flag | Type | Required | Default | Effect |
|---|---|---|---|---|
| `--verbose` | boolean | no | `false` | Adds per-row adapter evidence (canonical root, installation ID, revisions, host-version status, and named file drift) to adapter rows. |
| `--json` | boolean | no | `false` | Emits the adapter resource evidence as `adapter_resources` JSON records instead of the human report. |

The report prints these sections in this order. Sections other than `TARGET HARNESS SET`, `SYNCED RESOURCES`, and `DRIFT` appear only when they have content.

The optional `ADAPTER RESOURCES` section covers enabled adapters selected from built-in, Git, local-directory, or hosted Marketplace adapters, and installations at each adapter's current root. Git content uses deployed lock evidence; local-directory content is read live. Recorded verification is historical evidence for the installed generation and is shown separately from current file drift; status never runs the host executable or probes its version.

| Section | Contents |
|---|---|
| `MANAGED INSTALLATION` | Present when an organization config manages the installation: its path and validation result. |
| `TARGET HARNESS SET` | Effective harness list and the configuration layer that supplied it. When resources selected by the user or organization use a different list than the repository's, a second row shows that list and its layer. |
| `EXACT REGISTRY LOCKS` | Source layer, canonical Git origin, declared ref, exact commit, and whether the cached snapshot is `available` or `missing`. |
| `SYNCED RESOURCES` | Resource kind, name, harness, source, collection and prerequisite origin (`VIA`, including `requires <kind>:<name>` for selected resources with recorded requirement provenance, whether selected directly, through a collection, or transitively), target path, registry, ref, and cache state. |
| `MARKETPLACE PINS` | Endpoint identity, registry, resource coordinate, installed name, exact revision and digest, acquisition mode, source layer, revocation and current state, cache state, and update availability. |
| `ADAPTER RESOURCES` | Current-root installed adapter resources, installation ID, recorded verification (`passed`, `failed`, pending, or unknown) with named check scope, recorded host-version status, pending `manual_setup`, unmet declared `requires`, runtime-evidence state, and independently checked owned-file drift. |
| `HARNESS TARGETS` | Target capabilities and resolved repository and machine roots. |
| `LOCAL REGISTRIES` | Registry entries declared in repository-personal configuration. |
| `ORPHANED FILES` | Generated files that a sync would remove. |
| `NAME COLLISIONS` | Registry overlap and resource-name collision diagnostics. |
| `UNMET REQUIREMENTS` | Advisory [resource prerequisites](./resource-prerequisites.md) with a typed `REASON` (`not-found`, `excluded`, or `source-not-configured`) and install hints. |
| `WARNINGS` | Configuration, resolution, and materialization warnings, with a remediation hint where one exists. |
| `DRIFT` | `In sync`, the number of files to write and remove, `Unknown (exact registry view incomplete)`, or `Unknown (Marketplace cache evidence missing; run 'agent-marketplace sync')` when a selected Marketplace pin lacks verified local cache evidence. Adapter file drift adds `N adapter file(s) drifted` to the summary or its `Unknown` form, so a drifted adapter file never reports `In sync`. |
| `ERRORS` | Configuration, catalog, materialization, or drift-inspection failures. |

Fatal resolution and error-severity materialization diagnostics return exit status 1 after the report is printed; warning-severity diagnostics do not affect the exit status.

## Configuration authoring

The CLI reads v4 roots and uses their `sources` and `resources` model for discovery, status, sync, and output. A root must declare `apiVersion: agent-marketplace/v4`. Included fragments may omit `apiVersion` and inherit v4 from the root.

Each source declares its kind:

- `git` sources require `ref` and use the owning layer's exact Git lock.
- `directory` sources are read live and never get a Git lock. Relative paths in the repository `.agents/config.yaml` and `.agents/config.local.yaml` roots are resolved from the repository root. User and organization configs and included fragments resolve them from the directory of the file that declares them.
- `marketplace` sources require a matching verified layer lock for explicit requests.

The [configuration reference](configuration.md) documents writing source declarations and resource groups by hand. Named Git and directory selections and harness changes use the v4 CLI and TUI editors. The CLI rejects unknown fields, mixed source kinds, invalid locators, and Marketplace lock evidence that does not match. Writable-layer locks can be generated online for explicit hosted requests. When the organization lock is intentionally absent, the CLI fetches and verifies organization Marketplace requests online without writing an organization lock. Offline acquisition without a lock, hosted rebind, and dynamic-selector snapshots remain unsupported; v4-only loading does not enable new hosted options.

## `doctor`

Reports repository detection, configuration diagnostics, harness capabilities and roots, Devin CLI compatibility, and unmet resource requirements.

```text
agent-marketplace doctor [flags]
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--repair` | boolean | no | `false` | Previews recovery actions for the ownership state of Devin and Codex shared configuration files and, on a terminal, asks you to confirm each one. |
| `--yes` | boolean | no | `false` | With `--repair`, adopts entries that exactly match the desired value without prompting. It never removes or replaces an entry. |

`doctor` detects a locally installed Devin CLI and reports whether it meets the 3000.3 compatibility floor. It recommends selecting the `devin` harness when a Devin CLI is installed but no harness list contains it. `sync` never needs a Devin binary, so none of these findings blocks it.

`--repair` covers `hooks.v1.json`, `config.json#hooks`, `mcp_config.json`, `.codex/hooks.json`, and `.codex/config.toml`. It sorts candidates into three groups: exact matches it can adopt, orphans it has evidence for (entries a completed sync wrote that are no longer wanted), and unmanaged entries whose key matches a selected resource but whose value differs. It lists every file it inspected, including files with nothing to repair, and it never edits harness lists. Without a terminal, it only previews, unless `--yes` can do byte-identical adoption. Removing an orphan or replacing a conflicting entry always needs a per-entry confirmation on a terminal, and the command takes a fresh backup first. `--yes` without `--repair` is an error.

For an unmet prerequisite whose `registry` hint matches no configured source, `doctor` also prints an explicit `unconfigured prerequisite source: <kind> "<resource>" requires <kind> "<name>" from <hint>` line followed by the suggested `install --from` command, with URL credentials redacted. The finding is warning-only: `doctor` never configures or fetches the hinted source, does not report it when the prerequisite is already satisfied by a selected resource with the same kind and name, and keeps its existing suppression for selected Marketplace providers that are still pending usable local evidence.

Compatibility findings do not block `sync`. Repair failures, corrupt ownership state, and unparseable shared files return exit status 1.

## `backup`

Manages backups of machine-scope harness output and of the user configuration. Backups live in `~/.agent-marketplace/backups/`. Alongside each harness backup, the `agents-config` directory holds archives of `~/.agents/config.yaml`, `~/.agents/lock.yaml`, and the `include` fragments inside `~/.agents/`, captured with the bytes on disk when the command started. Configuration archives follow the same retention and appear in their own `backup list` group; `backup restore` does not restore them. Extract one by hand with `mkdir -p ~/.agents && tar -xzf ~/.agent-marketplace/backups/agents-config/<timestamp>.tar.gz -C ~/.agents`.

```text
agent-marketplace backup <command>
```

### `backup create`

Creates an on-demand backup of the machine paths Agent Marketplace currently manages, then applies the configured backup rotation.

```text
agent-marketplace backup create
```

On success it prints `Backup created for: <targets>`, naming `agents-config` when it wrote a configuration archive. When backups are disabled in config, it prints `Backup is disabled in config; skipping.` and exits successfully. When no machine paths are managed, it prints `No managed paths to back up.` If configuration cannot be resolved, it prints each error and exits with status 1.

### `backup list`

Prints `Backups directory: <path>`, then the backup timestamps grouped by harness target, with configuration archives under an `agents-config` group. With no backups, it prints `No backups found.`

```text
agent-marketplace backup list
```

### `backup restore`

Copies the latest backup over the selected machine harness root. Files that are not in the backup stay in place.

```text
agent-marketplace backup restore --target <harness>
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `-t`, `--target` | string | yes | none | Harness target: `claude`, `codex`, `cursor`, `devin`, `factory`, `gemini`, or `windsurf`. |

On success it prints `Overlay-restored <target> from backup <timestamp>`. The command refuses a target root that is not a directory or is a symbolic link, and creates the root when it does not exist. `--target agents-config` fails with an error naming manual `tar` extraction and changes nothing on disk.

## `gc`

Removes cache entries that are no longer reachable from the validated configuration and active locks in the current context: the organization, user, current repository, and personal-local layers, including their includes. This covers mutable and exact Git cache entries and unreferenced hosted Marketplace artifacts.

What `gc` keeps:

- Exact Git snapshots referenced by a locked source and commit.
- Git object stores whose canonical source URL appears in a lock or in configuration, including organization sources with no organization lock.
- Marketplace blobs, manifests, revision metadata, and index-only occurrence snapshots referenced by exact configured pins.
- Protected derived-cache namespaces and persistent coordination locks.

It removes unreferenced object stores and abandoned staging directories.

The cache is shared by all your repositories, but `gc` only looks at the current one. Running it in repository A can delete a source that only repository B uses. B then has to fetch it again, which fails offline or when the remote no longer has the locked commit. `--dry-run` reports what would be deleted without deleting it.

`gc` first finishes any pending dependency-transaction recovery, holding the shared exact-cache lease while it publishes the recovered config and lock state. It then takes the exclusive exact-cache lease and reloads every applicable configuration layer and lock before deciding what is reachable. Missing required locks, malformed configuration or locks, and untrusted locks block deletion. A present organization lock must also match its configuration.

```text
agent-marketplace gc [flags]
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--dry-run` | boolean | no | `false` | Lists cache entries that would be removed without deleting them. |

The command prints one line per removed entry, followed by two totals:

```text
Removed 2 cache entries
Removed 1 marketplace artifact directories
```

With `--dry-run`, each line starts with `Would remove` instead.

## `serve`

Runs a hosted Marketplace from a separate [Marketplace operator configuration](marketplace-operator-configuration.md).

```text
agent-marketplace serve --config <path> [--role api|worker|all]
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--config` | path | yes | none | Marketplace operator YAML file. |
| `--role` | string | no | `all` | `api` runs the public and operations listeners, `worker` runs background indexing and serves `/metrics` on the operations listener, and `all` runs both. |

At startup the command opens the configured stores, makes sure the Marketplace instance exists, and applies configured revocations before either role reports ready. It runs until it is cancelled or a role fails.

### `serve reindex`

Queues and processes refresh work outside the scheduler.

```text
agent-marketplace serve reindex [registry-slug-or-id] --config <path>
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--config` | path | yes | none | Marketplace operator YAML file. |

With no registry argument, the command reindexes every configured registry. With one slug or ID, it reindexes only that registry. It applies revocations before fetching and checks store readiness after processing. Each refresh runs even when the registry's commit and configuration are unchanged; a reindex that matches an already-active refresh of the same commit and configuration coalesces onto it instead of queueing another job.

### `serve reset`

Resets one registry's generated catalog during a maintenance window. It accepts exactly one registry slug or ID; there is no all-registry default.

```text
agent-marketplace serve reset <registry-slug-or-id> --config <path> --dry-run
agent-marketplace serve reset <registry-slug-or-id> --config <path> --confirm-maintenance
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--config` | path | yes | none | Marketplace operator YAML file. |
| `--dry-run` | boolean | no | `false` | Reports affected row counts without resetting catalog data. Takes precedence over `--confirm-maintenance`. |
| `--confirm-maintenance` | boolean | for reset | `false` | Confirms all API/workers are stopped, metadata is backed up, and controllable shared caches are invalidated. |

Reset deletes the selected registry's resource revisions, assessments, collections, occurrence and publication history, current catalog pointers, and blob-ownership references in one metadata transaction. Its refresh status becomes unknown. Registry settings, managed configuration and administrative history, policies, revocations, other registries, and all blob bytes remain intact. Shared blobs are not deleted. Database-managed mode resolves the selector from managed configuration rather than stale operator YAML.

The command refuses a destructive reset while any job holds a live lease, but cannot verify external process shutdown or cache invalidation. The registry is unavailable until a subsequent `serve reindex <registry-slug-or-id> --config <path>` succeeds; reindexing is not automatic. References from other registries may be unavailable until rebuilding completes, and historical revisions absent from the current source are not recovered by reindexing. Existing locks and cached revision metadata may need refreshing. Reset does not make older clients compatible with newer artifact contents.

Both modes open the configured stores, including normal schema initialization. Output begins with `Would reset catalog` or `Reset catalog`, followed by per-table row counts. The command returns nonzero on invalid arguments, missing confirmation, an unknown registry, live job leases, or a storage failure; a failed metadata transaction rolls back the reset.

### `serve adopt`

Adopts catalog settings during a controlled maintenance window and records the database as the configuration authority.

```text
agent-marketplace serve adopt --config <path> --actor <id> --reason <text> --idempotency-key <key> --confirm-maintenance
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--actor` | string | yes | none | Operator identity recorded in the maintenance audit. |
| `--config` | path | yes | none | Path to the Marketplace operator config file. |
| `--confirm-maintenance` | boolean | yes | `false` | Confirms all API and worker processes are stopped, backups exist, and shared caches are invalidated. The command refuses to run without it. |
| `--idempotency-key` | string | yes | none | Stable key reused when retrying this adoption. |
| `--reason` | string | yes | none | Reason recorded in the adoption audit. |

Adoption requires a controlled maintenance window: every API and worker process stopped, the database and blob storage backed up, and controllable shared caches invalidated. The command does not verify external process shutdown or cache invalidation. The configuration file must set `management.mode: database`. On success it prints `Adopted marketplace configuration at revision <n>. Database authority is durable; runtime safety checks still apply.`

## `deinit`

Removes the files Agent Marketplace manages for one scope. User scope also removes orphaned registry caches, but keeps the machine output that organization requirements still resolve to. A present organization lock is read exactly, and an invalid lock stops the teardown. When the organization lock is absent, a normal `deinit` may fetch the organization registry to keep its output and cache. `--dry-run` never fetches, so an uncached, unlocked organization registry produces a warning. Configuration files stay unless you pass `--purge-config`.

```text
agent-marketplace deinit [flags]
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--scope` | string | no | `user` | Teardown scope: `user`, `repo`, or `local`. `repo` and `local` both remove repository-scoped output. |
| `--purge-config` | boolean | no | `false` | Also deletes the scope's configuration file and the lockfile it owns, including an orphaned lock. Other layers and included fragments stay. Transaction coordination files and unrelated recovery records stay. A pending transaction that touches these files blocks the purge until it is recovered. |
| `--dry-run` | boolean | no | `false` | Reports the output, caches, configuration files, and lockfiles that would be removed, without deleting them. |

The output reports `Removed <n> managed artifact(s)` (or `Would remove ...` with `--dry-run`), or `No managed artifacts to remove`, followed by each removed cache and purged file.

Unreadable configuration does not stop the teardown. The command prints a warning, assumes the default materialization mode, and notes that output created in another mode may remain.

## `adapter`

Manage local trust receipts and lifecycle for desktop app adapters.

`adapter list` and `adapter show` read local configuration, deployed locks, cached adapter bytes, and trust receipts only. They never fetch registries, resolve resources, write state or locks, or run host commands.

### `adapter list`

Lists built-in and configured adapters from shipped definitions, already-deployed Git lock and hosted Marketplace cache evidence, and live local-directory adapter declarations, so configured local-directory and Git adapters appear alongside the built-ins:

```text
agent-marketplace adapter list [--json]
```

The table shows adapter ID, source, revision digest, selected resource count, and local status. A configured adapter is marked enabled when it appears in the effective target selection; trust status (`trusted`, `pending-trust`, `not-selected`, `adapter-unavailable`) is reported alongside it. Built-ins remain visible alongside a configured adapter with the same ID. `--json` emits summary records including `selected_count` without full adapter definitions.

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--json` | boolean | no | `false` | Emit indented JSON adapter summaries instead of the human-readable table. |

### `adapter show`

Displays one built-in or configured adapter definition:

```text
agent-marketplace adapter show <adapter-id> [--json]
```

A bare ID prefers its configured adapter and otherwise selects a built-in; use `builtin:<adapter-id>` to select a shipped definition explicitly. The output includes identity, status, platforms, user-root defaults and override, `allowed_bases`, supported kinds, aggregates, checks, and shipped names. Unknown IDs fail with `target.profile.not-found`. `--json` emits the validated authored definition with stable field names.

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--json` | boolean | no | `false` | Emit the adapter definition as indented JSON instead of human-readable YAML-style detail. |

### `adapter trust`

```text
agent-marketplace adapter trust <adapter-id> [--enable] [--json]
```

Reads the selected adapter from its source: built-in adapter bytes, the exact Git commit in the deployed v2 acquisition lock, live contained bytes from a local directory, or cached hosted Marketplace evidence. It displays a human-readable permission summary on standard error — target directory, `May write:` paths, `May run:` exact host commands (or `none`), and `Selected:` resource counts — and requires typing `yes` in a terminal. It writes one owner-private local trust receipt and prints `Next:` commands. Trusting does not install resources, execute host commands, or fetch adapter data. Pass `--enable` to also enable the adapter in user config after trusting. `--yes` is rejected; `--json` writes the indented result to standard output and keeps the confirmation prompt on standard error.

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--enable` | boolean | no | `false` | Also enable the adapter in user config after trusting. |
| `--json` | boolean | no | `false` | Print the trust result as 2-space-indented JSON on standard output. |

The trust binding includes the future installation ID for that trusted target root. It identifies the root and state location, not an installed resource. For a `deliver: register` adapter, the binding also binds the declared `inventory`, `register`, and `unregister` command argv to the trusted canonical executable path and SHA-256 digest.

### `adapter enable`

```text
agent-marketplace adapter enable <adapter-id>
```

Adds a selected, admitted adapter to the existing v4 user config. This is a config-only change; it does not trust the adapter, install resources, or run sync. It uses deployed Git lock evidence, live local adapter bytes, or cached hosted Marketplace evidence without fetching a source. An existing user config is required.

### `adapter disable`

```text
agent-marketplace adapter disable <adapter-id>
```

Removes an adapter from the user target list without changing its source selection, trust receipt, or installed files. Removing the last target from a `harnesses:` list, or from an inherited list without an authored `targets:` key, is refused with guidance to upgrade readers and rename the key. To represent no targets explicitly, use a `targets:` list; `targets: []` disables inheritance. The command requires an existing v4 user config and does not sync or remove resources. Disabling never invokes a register adapter's `unregister` command or drops durable register ownership records.

### `adapter retire`

```text
agent-marketplace adapter retire <adapter-id-or-installation-id>
```

Retires an installation recorded in the current XDG state root. You may pass either the 64-hex installation ID or an `<adapter-id>` when that adapter has a single active installation; when several installations match, the refusal lists the candidate installation IDs. The command shows what it will remove on standard error and requires typing `yes` in a terminal; `--yes` is rejected. Target selection, trust receipts, and deployed locks are left intact. A still-enabled adapter can be installed again by a later sync.

For a place-only installation, the adapter need not still be selected and the root override may have changed. The preview lists the recorded root, removable files, and ceded files. Retirement removes only unchanged files whose recorded parent identity is still proven and refuses if a recorded parent cannot be proven. It prunes unchanged, proven-owned aggregate entries, clears ceded tombstones, and preserves edited and unmanaged files and entries. Files, aggregate entries, and ownership are updated transactionally. Caches and directories are left intact.

For a register-mode installation, the recorded adapter must still be selected and trusted for the recorded root and state store. The preview lists each registration ID and its recorded path. After confirmation, the command re-verifies the executable digest and requires live inventory to match the recorded path before running `unregister`. It commits removal only after inventory confirms the ID is absent.

## `resource`

Validate, pack, and verify adapter resources.

### `resource validate`

Validate either a local `resource-import/v1` manifest or a curated resource directory against its adapter:

```text
agent-marketplace resource validate --adapter <file|builtin:<adapter-id>> (--source <directory> --import <file> | --resource <curated-directory>) [--destination <directory>] [--json]
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--adapter` | string | yes | none | Path to the local adapter file, or `builtin:<adapter-id>` for a built-in adapter such as `builtin:herdr-app`. |
| `--source` | string | import mode | none | Directory containing mapped payload, aggregate fragment, and excluded source files. |
| `--import` | string | import mode | none | Path to the `agent-marketplace.io/resource-import/v1` manifest. |
| `--resource` | string | curated mode | none | Curated resource directory containing `agent-marketplace.yaml` and `payload/`; mutually exclusive with `--source` and `--import`. |
| `--destination` | string | no | not requested | Existing local directory to check for conflicts and predicted ownership changes, even outside the adapter's allowed bases. |
| `--json` | boolean | no | false | Emit the versioned report as 2-space-indented JSON instead of the default human-readable summary. |

Use exactly one input form: `--source` with `--import`, or `--resource`. By default, the command prints a human-readable summary of status, adapter, resource, mappings, fragments, exclusions, requirements, manual setup, destination checks, and diagnostics. `--json` emits a 2-space-indented report with `schema_version: 1` and the existing fields. Both modes exit nonzero on refusal and include stable diagnostics. It validates mappings and aggregate fragments against the adapter; fragment JSON entries must fit the adapter's declared aggregate container allowlist. A kind that declares aggregates and no `into:` directories may ship fragments alone. Curated mode reads the resource's `agent-marketplace.yaml` and `payload/` directly and reports its mappings, fragments, requirements, and manual setup. With `--destination`, it applies the place collision rules — including unmanaged same-key aggregate entries — and reports predicted claims without writing files or ownership state. This local-only command does not load consumer configuration or acquisition locks, contact registries, request trust, probe a host, or run resource code.

### `resource pack`

```text
agent-marketplace resource pack --adapter <file|builtin:<adapter-id>> --source <directory> --import <file> --out <registry-directory>
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--adapter` | string | yes | none | Path to the local adapter file, or `builtin:<adapter-id>` for a built-in adapter such as `builtin:herdr-app`. |
| `--source` | string | yes | none | Directory containing mapped payload, aggregate fragment, and excluded source files. |
| `--import` | string | yes | none | Path to the `agent-marketplace.io/resource-import/v1` manifest. |
| `--out` | string | yes | none | Registry root directory where `resources/<adapter>/<kind>/<name>/` will be written. |

The command validates inputs before writing `resources/<adapter>/<kind>/<name>/agent-marketplace.yaml` and byte-identical `payload/` files. It preserves declared display files, metadata, and supported modes. An invalid import or an existing resource directory, even an empty one, causes the command to refuse without changing `--out`. If the final directory sync or the write to standard output fails after publication, the resource may already exist at the destination. The command does not execute resource code or installers.

### `resource verify`

```text
agent-marketplace resource verify <adapter-id>.<local-kind>/<name> [--installation <id>]
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--installation` | string | no | active installation | Explicit 64-hex installation ID; inferred from the sole recorded installation for `<adapter-id>` when omitted. |

Runs only the named trusted check for an already-installed resource. It records the exact resource and adapter revisions, generation, and check result without installing, activating, repairing, or synchronizing resources. When `--installation` is omitted, the command infers the active installation for `<adapter-id>` from the current configuration and XDG state root; when several installations match, the refusal lists the candidate installation IDs. An explicit `--installation` must still match the current trusted root. When the adapter declares a trusted `version_probe`, the command probes the host version before the check and records that status; without a declared probe it records the host-version status as `unknown`.

## `telemetry`

Reads and changes your telemetry preference and local telemetry state. When an organization config sets a telemetry level, that level applies instead of your preference, and the organization can also lock the endpoint. See the [telemetry reference](telemetry.md).

```text
agent-marketplace telemetry <command>
```

### `telemetry status`

Prints the effective level and its source, the endpoint hostname, header references, retention policy, community-reporting state, whether the installation is managed, the installation ID, queue statistics, the number of retained diagnostic payloads, the last delivery failure, and any fields locked by the organization.

```text
agent-marketplace telemetry status
```

Header values are never printed.

### `telemetry enable`

Sets your telemetry level, and optionally a user-managed OTLP/HTTP endpoint. The user config must already exist; otherwise the command tells you to run `agent-marketplace init` first.

```text
agent-marketplace telemetry enable --level <level> [--endpoint <url>]
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--level` | string | yes | none | `basic` or `detailed`. `off` is rejected; use `telemetry disable` instead. |
| `--endpoint` | URL string | no | existing effective endpoint | Stores a user endpoint. Refused when organization policy sets the endpoint. |

A level lower than the organization's level is rejected. On success the command prints `Telemetry enabled at "<level>"`.

### `telemetry disable`

Sets your telemetry preference to `off` and prints `Telemetry disabled for user preference.`

```text
agent-marketplace telemetry disable
```

If organization policy keeps telemetry on, the command also prints `Organization policy keeps telemetry active at "<level>".`

### `telemetry preview`

Writes a representative payload to a local file without sending it.

```text
agent-marketplace telemetry preview --level <level>
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--level` | string | yes | none | Preview level: `basic`, `detailed`, or `diagnostic`. |

A diagnostic preview asks for confirmation on a terminal. Without a terminal, it is refused and writes no payload. The output prints `Preview payload written to <path>` with the level, endpoint host, retention policy, and header references.

### `telemetry purge`

Removes queued telemetry records and retained diagnostic payloads, then prints how many of each it removed. It does not reset the installation ID or change telemetry preferences.

```text
agent-marketplace telemetry purge
```

### `telemetry reset-id`

Replaces the installation ID and purges pending telemetry tied to the old ID. The output prints `Installation ID reset. New ID: <id>`.

```text
agent-marketplace telemetry reset-id
```

## `tui`

Starts the interactive terminal UI for browsing Git registries and hosted Marketplaces, editing selections, choosing harnesses, and syncing. See the [terminal UI reference](tui.md) for keys and screens.

```text
agent-marketplace tui
```

The command finds the repository root from the current directory and uses your home directory for machine-scope configuration and output. It shows configured resources before any network discovery, loads up to 50 free-text results from each Marketplace (a single kind query reaches every match), and starts a Marketplace search 250 milliseconds after you stop typing. Discovery results stay fresh for five minutes and can be shown as stale results for up to 24 hours when an endpoint fails.

Marketplace installation verifies the exact revision before saving it. Security findings show the verified preview and require confirmation; capability metadata alone does not. Blocked and revoked resources stay visible but cannot be installed.

## `completion`

Generates shell completion scripts with Cobra's built-in completion commands.

```text
agent-marketplace completion bash [--no-descriptions]
agent-marketplace completion zsh [--no-descriptions]
agent-marketplace completion fish [--no-descriptions]
agent-marketplace completion powershell [--no-descriptions]
```

| Flag | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `--no-descriptions` | boolean | no | `false` | Leaves command and flag descriptions out of the generated completions. |

The script is written to standard output.

## Exit statuses

| Status | Condition |
|---:|---|
| `0` | The command succeeded. Warnings, such as a missing target set for `list`, unmet advisory [prerequisites](./resource-prerequisites.md), or non-blocking compatibility findings, do not change this status. |
| `1` | Argument validation, configuration loading, registry access, resolution, conversion, materialization, repair, backup, or filesystem work returned an error. |
| `1` | `sync --check` found drift, or `lock --check` found a lock that would change. |
| `1` | `sync --strict` found a selected resource that was missing or malformed, or an unmet prerequisite. |

The CLI defines no other numeric statuses. Argument and runtime errors are printed to standard error, each followed by at least one `hint: ` line naming the suggested next step; see [What to do](./diagnostics.md#what-to-do) in the diagnostics reference. Reports and normal results are printed to standard output.
