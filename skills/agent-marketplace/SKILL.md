---
name: agent-marketplace
description: >
  Browse, search, install, load, update, remove, and inspect AI agent skills,
  MCP servers, plugins, commands, subagents, hooks, collections, and desktop
  adapter resources (such as Herdr App mods, layouts, themes, icons, or
  shortcuts) via agent-marketplace. Trigger when someone wants to discover or
  add agent tools or adapter resources, trust, enable, verify, or retire
  adapters, check installed resources or sync drift, configure
  `.agents/config.yaml` and target harnesses, or repair locks and shared
  harness config ownership.
metadata:
  tags:
    - cli
    - skills
    - mcp
    - plugins
    - setup
    - target-profiles
    - herdr-app
---

# agent-marketplace

Manage AI agent skills, MCP servers, plugins, commands, subagents, hooks, and
collections with the `agent-marketplace` CLI. Pass an explicit subcommand on
every call; bare `agent-marketplace` on a TTY launches the interactive TUI
(`AGENT_MARKETPLACE_NO_TUI=1` disables it).

Use `agent-marketplace <command> --help` for exhaustive flags. For full
documentation, use [agent-marketplace.io/docs](https://agent-marketplace.io/docs/):
fetch `https://agent-marketplace.io/llms.txt` for the complete page index or
append `.md` to any `https://agent-marketplace.io/docs/<path>` URL for raw
Markdown; share the clean URL without `.md` when linking users.

## 1. Orient first

Run a read-only status check before browsing, installing, editing config, or
debugging missing files:

```bash
agent-marketplace status
```

- **CLI missing**: direct the user to [Install](https://agent-marketplace.io/docs/install).
- **No targets (`TARGET HARNESS SET` is `none configured`)**: ask which
  harnesses the user uses (valid IDs: `claude`, `codex`, `cursor`, `devin`,
  `factory`, `gemini`, `opencode`, `windsurf`).
  - If `~/.agents/config.yaml` does not exist yet, initialize it with the
    user's selected harnesses (non-interactive shells require `--harnesses`):

    ```bash
    agent-marketplace init --harnesses <selected-harnesses>
    ```

  - If `~/.agents/config.yaml` already exists without `harnesses:`, `init`
    leaves it unchanged; add `harnesses: [...]` to the existing user or repo
    config and re-run `agent-marketplace status`.

## 2. Browse and discover

Pick the read-only command for the source type:

```bash
# Configured Git and directory registries
agent-marketplace list [--kind skill|command|subagent|hook|mcp|plugin|collection]

# Hosted Marketplace endpoints (prefer JSON; plugins are not indexed here)
agent-marketplace search [query] [--kind skill|command|subagent|hook|mcp|collection] \
  [--marketplace <alias|url|all>] --output json

# Ad-hoc Git, GitHub, or GitLab URL (reads without editing config)
agent-marketplace list --from <url> [--ref <ref>] [--path <path>] [--kind <kind>]

# Configured plugin: MEMBERS, FILES, TARGET DELIVERY, LOSSES, and BLOCKERS
agent-marketplace inspect plugin/<name>
```

**Done when** matching candidates are listed with `KIND`, `NAME`, source, and
`STATUS` (plus plugin delivery/blockers from `inspect`) so the user can pick
what to load and at which scope.

## 3. Install and load

Choose scope to match intent: `--scope user` (default, `~/.agents/config.yaml`),
`--scope repo` (committed `.agents/config.yaml`), or `--scope local`
(gitignored `.agents/config.local.yaml`).

```bash
# Configured registry (multiple names allowed; --kind disambiguates)
agent-marketplace install <name>... [--kind skill|command|subagent|hook|mcp|plugin] [--scope user|repo|local]
agent-marketplace install <collection-name> [--scope user|repo|local]
agent-marketplace install --tag <tag> [--kind <kind>] [--scope user|repo|local]
agent-marketplace install --all [--kind <kind>] [--registry <url>] [--scope user|repo|local]

# Ad-hoc Git/web URL (omit <name> to install the entire registry with all: true)
agent-marketplace install --from <url> [<name>...] [--ref <ref>] [--path <path>] [--kind <kind>] [--scope user|repo|local]

# Hosted Marketplace: register endpoint, then install by alias locator or browser URL
agent-marketplace install <marketplace-url> [--scope user|repo|local]
agent-marketplace install <alias>:<registry>/<kind>/<name>[@sha256:<hex>] [--as <local-name>] [--scope user|repo|local] [-v]
```

- **Marketplace security findings**: `install` verifies artifacts before
  writing. Off a TTY, findings stop the command without writing; present the
  findings to the user and pass `--accept-risk` (or `--yes`) only after explicit
  confirmation. Revoked or blocked revisions cannot be approved.
- **Plugins**: declare a `format:` Git or directory source (e.g.
  `claude-marketplace`, `claude-plugin`, `agent-plugin`) in v4 config, preview
  with `inspect plugin/<name>`, then run `sync`. See
  [Install a plugin](https://agent-marketplace.io/docs/how-to/install-plugins).

**Done when** the command exits `0`, `agent-marketplace status` (or
`sync --check`) reports `DRIFT: In sync` with no unexpected `ERRORS`, and you
have surfaced the installed resources, scope, target harnesses, and any
`Hook changes`, `UNMET REQUIREMENTS`, `NAME COLLISIONS`, or
`materialize.codex.trust-review` notices.

## 4. Sync, update, remove, and repair

```bash
# Reconcile writable locks and harness output
agent-marketplace sync
agent-marketplace sync --check          # read-only drift check; exits 1 on drift or error
agent-marketplace sync --locked         # CI: require fresh locks, forbid config/lock writes
agent-marketplace sync --offline        # trusted local caches only
agent-marketplace sync --strict -v      # fail on missing selections or unmet prerequisites
agent-marketplace sync --prune-stale    # drop non-required selections missing upstream

# Preview then apply upstream updates (--bump advances eligible version-tag refs)
agent-marketplace update --dry-run [--include-diff] [--scope user|repo|local|all]
agent-marketplace update [--bump] [--scope user|repo|local|all] [--registry <url>]

# Remove explicit selections or record exclusions for collection/tag/all selections
agent-marketplace remove <name> [--kind <kind>] [--scope user|repo|local]
agent-marketplace remove --from <url> [<name>] [--ref <ref>] [--path <path>] [--scope repo|user|local]

# Local diagnostics and Devin/Codex shared-aggregate ownership repair
agent-marketplace doctor
agent-marketplace doctor --repair [--yes]
```

- When a resource is active in both machine and repo scopes, pass `--scope`
  explicitly on `remove`. Repo/local scope never hides machine resources, and
  `required: true` org resources cannot be removed.
- `doctor --repair --yes` adopts byte-identical matches only; orphan removal
  and conflict replacement always require interactive per-entry confirmation.

## 5. Reading CLI output, statuses, and diagnostics

### `status`

Read-only. Always prints `TARGET HARNESS SET`, `SYNCED RESOURCES`, and `DRIFT`,
plus other sections when populated. Exits `1` after printing when fatal
resolution or error-severity materialization diagnostics exist; warnings exit `0`.

| Section | Meaning |
|---|---|
| `MANAGED INSTALLATION` | Org config `/etc/agent-marketplace/config.yaml` is active; shows path and validation state. |
| `TARGET HARNESS SET` | Effective harnesses and owning layer (two rows when repo and user/org lists differ). |
| `EXACT REGISTRY LOCKS` | Layer, Git origin, ref, commit, and `SNAPSHOT` (`available` or `missing`). |
| `SYNCED RESOURCES` | Kind, name, harness, layer, collection `VIA`, target path, registry, ref, and cache state. |
| `PLUGIN REVISIONS` | Locked vs installed revision per target and any `BLOCKING DIAGNOSTIC`. |
| `MARKETPLACE PINS` | Pin coordinates, `STATE` (`current`, `cached`, `update-available`, `stale`, `missing`, `revoked`, `unavailable`), `CACHE`, and `UPDATE_AVAILABLE`. |
| `HARNESS TARGETS` | Capabilities and resolved repo/machine roots per target. |
| `ORPHANED FILES` / `LOCALLY EXCLUDED` | Generated files `sync` would prune / selections excluded by `config.local.yaml`. |
| `NAME COLLISIONS` / `UNMET REQUIREMENTS` | Cross-source collisions (one winner materializes, except hooks) / advisory `metadata.requires` gaps (warn only unless `sync --strict`). |
| `DRIFT` | `In sync`, `<N> file(s) to write / remove`, `Unknown (exact registry view incomplete)`, or `Unknown (Marketplace cache evidence missing; run 'agent-marketplace sync')`. |
| `WARNINGS` / `ERRORS` | Non-fatal warnings with remediation / blocking failures causing exit `1`. |

### `list`, `search`, and `sync`

- **`list`**: `STATUS` is `available`, `enabled`, `required (org)`,
  `malformed: <reason>`, or a plugin refusal code; appends an out-of-sync count
  or unknown Marketplace cache line when applicable.
- **`search --output json`**: returns `{"results": [...], "errors": [...]}`,
  where `results` is `null` when no matches are found and `errors` is omitted
  when no endpoint failed (handle `null`/absent fields rather than assuming
  arrays). Partial endpoint failures warn on stderr and exit `0` when at least
  one result is returned; exits non-zero when an explicit `--marketplace` target
  fails (which returns before writing JSON, leaving stdout empty—check the exit
  code and stderr before parsing stdout) or when any endpoint fails and no
  results are returned (even if another endpoint succeeded with zero matches).
- **`sync`**: prints `Installed N  Removed N  Malformed N  Errors N` plus a
  `Hook changes` listing whenever owned hooks change (always surface it to the
  user). `sync --check` is silent on exit `0` when in sync and lists planned
  changes on exit `1`.

### Diagnostic codes and `hint:` lines

Every CLI error starts with a stable dot-separated code (match on the code, not
prose) followed by a `hint:` line naming the concrete next action.

| Code | Action |
|---|---|
| `dependency.recovery-required` | A prior write crashed mid-transaction; read-only commands refuse without replaying. Run plain `agent-marketplace sync` or `lock` to recover. |
| `v4.api-version-required` / `v4.api-version` / `v4.legacy-key` | Root lacks exact `apiVersion: agent-marketplace/v4` or keeps legacy keys. No `migrate` command ships in this CLI; direct the user to convert with an older released migrator (`v4.1.4`) per [Convert configuration](https://agent-marketplace.io/docs/how-to/migrate-configuration) (or their admin for org config). Never relabel legacy keys as v4. |
| `lock.stale` / `lock.snapshot-unavailable` | Lock disagrees with config or snapshot is missing; run `sync` or `lock`. |
| `v4.marketplace-lock-required` / `-mismatch` | Run a writing `sync` or `lock` for writable layers; for an intentionally absent org lock, run online `sync` or `sync --check`. |
| `hook.remove-unowned` | Removal would leave an unowned active hook; inspect the named native file or run `doctor --repair`. |
| `config.edit.include-owned` | Selection lives in an `include:` fragment; edit that file directly. |
| `materialize.codex.trust-review` | Sync edited repo `.codex/hooks.json` or `.codex/config.toml`; tell the user Codex may require trust review. |

## 6. Configuration essentials (`agent-marketplace/v4`)

| Layer | Config | Lock |
|---|---|---|
| Organization | `/etc/agent-marketplace/config.yaml` | `/etc/agent-marketplace/lock.yaml` (optional) |
| User | `~/.agents/config.yaml` | `~/.agents/lock.yaml` |
| Repository | `<repo>/.agents/config.yaml` | `<repo>/.agents/lock.yaml` (commit both) |
| Repo personal | `<repo>/.agents/config.local.yaml` | `<repo>/.agents/lock.local.yaml` (gitignored) |

- **Target harnesses**: repo/local selections use the first non-empty
  `harnesses:` in repo → user → org; user/org selections use user → org → repo
  (never combined; per-group `harnesses:` narrows only). `targets:` is an alias
  of `harnesses:` (declaring both is refused; `targets: []` is valid only in
  the user file to select no machine targets).
- **Strict v4**: every existing root requires exact `apiVersion: agent-marketplace/v4`
  (included fragments may omit it). Unknown fields, YAML aliases/merge keys, and
  duplicate keys fail closed (`v4.*`). Relative `directory:` paths resolve from
  the repo root in `.agents/config*.yaml` and from the declaring file elsewhere.

```yaml
apiVersion: agent-marketplace/v4
harnesses: [claude, codex, factory]
sources:
  team:
    git: git@github.com:example-org/agent-resources.git
    ref: v1.4.0
    path: resources              # optional subdirectory
  local:
    directory: ./agent-resources # live, never locked
  company:
    marketplace: https://marketplace.example.com
  team-plugins:
    git: https://github.com/example-org/plugins.git
    ref: v1.0.0
    format: claude-marketplace
resources:
  team:
    include: [skill/code-review, command/release, collection/onboarding]
    tags: [platform]
    exclude: [skill/legacy-review]
  local: [skill/scratch]
  company:
    - shared/skill/review:
        revision: sha256:<64 lowercase hex>
  team-plugins:
    include: [plugin/review-kit]
```

## 7. Documentation (`agent-marketplace.io`)

Consult or link these pages when a branch needs deeper detail (append `.md` to
fetch raw Markdown; check `https://agent-marketplace.io/llms.txt` for all pages):

| Topic | Documentation |
|---|---|
| Setup and CLI flags | [Quick start](https://agent-marketplace.io/docs/quick-start), [CLI reference](https://agent-marketplace.io/docs/reference/cli) |
| v4 schema, layers, `include:` | [Configuration](https://agent-marketplace.io/docs/reference/configuration), [Layers](https://agent-marketplace.io/docs/reference/configuration-layers) |
| Per-harness paths and `.gitignore` | [Harnesses & output paths](https://agent-marketplace.io/docs/reference/harnesses-and-output-paths) |
| Hosted Marketplaces and locators | [Browse](https://agent-marketplace.io/docs/how-to/browse-marketplace-resources), [Install](https://agent-marketplace.io/docs/how-to/install-from-a-marketplace), [Locators](https://agent-marketplace.io/docs/reference/marketplace-resource-locators) |
| Plugins, delivery, and support matrix | [Install plugins](https://agent-marketplace.io/docs/how-to/install-plugins), [Plugin support](https://agent-marketplace.io/docs/reference/plugin-support) |
| Adapters and desktop app resources | [Adapters reference](references/target-profiles.md) (and use the `target-package-authoring` skill to author, validate, or pack adapter resources) |
| Bundles, collections, prerequisites | [Bundles](https://agent-marketplace.io/docs/how-to/install-resource-bundles), [Collections](https://agent-marketplace.io/docs/reference/collections), [Prerequisites](https://agent-marketplace.io/docs/reference/resource-prerequisites) |
| Drift, diagnostics, revocations, rollbacks | [Drift](https://agent-marketplace.io/docs/how-to/troubleshoot-sync-drift), [Diagnostics](https://agent-marketplace.io/docs/reference/diagnostics), [Revoked](https://agent-marketplace.io/docs/how-to/respond-to-a-revoked-resource), [Updates](https://agent-marketplace.io/docs/how-to/review-and-roll-back-updates) |
| Shared-file ownership and repair | [Repair ownership](https://agent-marketplace.io/docs/how-to/repair-owned-shared-configuration), [Ownership model](https://agent-marketplace.io/docs/explanation/shared-configuration-ownership) |
| Lockfiles and CI reproducibility | [Lockfiles](https://agent-marketplace.io/docs/reference/lockfiles), [Reproducibility](https://agent-marketplace.io/docs/how-to/keep-resources-reproducible) |
| Pre-v4 conversion | [Convert configuration](https://agent-marketplace.io/docs/how-to/migrate-configuration) |

## Gotchas

- **No selection or no target = no output**: a `sources:` entry without a
  `resources:` selection only appears in `list`; missing output under a harness
  root usually means that harness is absent from `TARGET HARNESS SET`.
- **Never hand-edit lockfiles**: let `sync`, `lock`, or `update` write
  `agent-marketplace-lock/v2`.
- **Keep `~/.local/state/agent-marketplace`**: durable ownership state for
  Devin, Codex, and Gemini MCP aggregates (not a cache). Deleting it leaves
  entries unmanaged; recover with `doctor --repair`.
- **`gc` sees only the current repo**: run `agent-marketplace gc --dry-run`
  first so you do not evict snapshots another repo's lock needs.
- **Private Git sources**: prefer SSH URLs; HTTPS fails when terminal prompts
  are disabled.
