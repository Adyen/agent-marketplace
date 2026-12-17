# Harness compilation library

This Go library converts AI-agent configuration resources from a canonical source format (the Claude plugin layout) into the layout each harness expects. It has eight conversion targets: Claude Code, Factory Droid, Cursor, Windsurf, Gemini CLI, Devin CLI, Codex, and OpenCode. Each target registers both a compiler and an ingester, so each one works as a `--from` source and as a `--to` destination. The library never decides which targets a caller uses.

## Design

The full architecture and public API are described in [docs/plans/2026-04-23-harness-compilation-design.md](./docs/plans/2026-04-23-harness-compilation-design.md).

## Quick start

Run these from this directory:

```bash
make build   # compile all packages
make test    # run tests
make lint    # vet and lint
```

`make lint` also runs `go mod tidy` and `go fmt ./...`, so it can rewrite files. This directory has no `go.mod` of its own, so `go mod tidy` acts on the repository's root module. The target runs `golangci-lint` only when it is installed.

## Update a shipped model catalog

For an ordinary model release, edit data rather than a translator:

1. Open [`modelpolicy/catalogs/<harness>.yaml`](modelpolicy/catalogs/). Add the provider-qualified identity under `models`, its native `model` spelling, and the reasoning combinations that the harness's **resource format** supports. Update `evidence.checked` and its first-party references; a session model list alone does not prove custom-agent field acceptance.
2. Encode reasoning with `{effort: high}` for a separate field, or an exact `{model: "claude-opus-5[effort=high]"}` when it belongs in the model identifier. Do not guess suffixes or equate levels such as `max` and `xhigh`. Use `families` for floating aliases, not for concrete versions.
3. Add an independently authored case to [`modelpolicy/testdata/conversions.yaml`](modelpolicy/testdata/conversions.yaml). Use canonical or cross-harness input so the case fails without the new catalog entry; an opaque same-harness round trip alone does not test a new mapping. For example:

   ```yaml
   - name: Terra high to Factory
     source: claude
     target: factory
     model: gpt-5.6-terra
     effort: high
     want_model: gpt-5.6-terra
     want_effort: high
   ```

4. From the repository root, run:

   ```sh
   make model-catalog-check
   ```

   Both Go test commands must exit zero. The gate checks catalog structure, ambiguous encodings, expected model/reasoning results, and public compiler fixtures without vendor executables or credentials. Run the normal repository verification gates before delivery as well.

Do not update `compile/mapping/models.go` for new releases: that table is frozen for legacy source-revision digest projection and the legacy mapping interface. Active subagent compilation uses `modelpolicy`. No Marketplace config migration or runtime model-catalog setting is required. A new native field format, unlike a new model ID, still needs serializer/resolver support and acceptance evidence.

Unresolved models produce warnings and omit the model field, never the whole resource. Source-native model strings retain `ModelSource` provenance through ingestion and canonical archives; same-harness preservation does not certify account availability. See the [catalog design reference](../../docs/plans/2026-09-21-harness-model-catalogs-design.md) for the schema and the Devin CLI-inventory evidence policy.

## Update a shipped hook or tool catalog

For a vendor update, change the embedded catalog and prove it with an independently written conversion fixture.

1. **Rename a tool.** In `toolpolicy/catalogs/<harness>.yaml`, move it to the new native spelling, keep the old spelling in `aliases`, and update `evidence.checked`. Verify the first-party refs support the emitted name and concept set. For a new tool, add its concept mapping; if no concept fits, review other harnesses for an equivalent before adding a concept to `toolpolicy/concepts.yaml`.
2. **Update hook environment names or events.** In `hookpolicy/catalogs/<harness>.yaml`, put the name emitted by the harness first and retain names it still sets. Add events as native-only unless the vendor documents the same timing and blocking role as an existing canonical event.
3. **Add one independent fixture.** Put a cross-harness case in `hookpolicy/testdata/conversions.yaml` under `matchers`, `events`, `env`, `timeouts`, or `allow_lists`. Write the expected output or diagnostic by hand rather than deriving it from the resolver or catalog.
4. **Run local checks.** From the repository root, run `make catalog-docs`, then `make catalog-check`. Both run offline. The check validates catalogs, fixtures, compiler matrix goldens, and freshness of `site/docs/reference/hook-and-tool-names.md`.
5. **Review evidence drift.** When an audit reports `source.evidence-changed`, re-read the first-party source before updating its SHA baseline.
6. **Review output changes.** Changing an actively tested native spelling may require deliberate compiler-matrix and golden updates. Real changes are not limited to a YAML entry, one fixture line, and the generated reference.

## Update a shipped plugin catalog

Plugin harness knowledge is catalog data, the same as hooks and tools: one YAML file per recognized package format in `pluginpolicy/formats/` and one per harness target in `pluginpolicy/catalogs/`.

1. **Add or correct a fact.** Edit the format or harness catalog with the vendor spelling as the key and a closed-enum outcome as the value. Update `evidence.checked` and keep the first-party refs that prove the fact; add the new ref URL as a `pluginpolicy` source in [`tools/model-catalog-audit/document_sources.go`](../../tools/model-catalog-audit/document_sources.go).
2. **Topology stays in Go.** Manifest paths, component directories, and catalog roots live in `target/package_layout.go`, validated like `NativeLayout`. A new recognized package format needs a format catalog and a package-layout entry together.
3. **Native delivery needs a probe.** `delivery.native.status: verified` is rejected unless it names a probe identifier defined in `tools/harness-compat` and a package format the harness `accepts`. Until a native probe exists, keep `unverified`.
4. **Run local checks.** From the repository root, run `make catalog-docs` (which refreshes `site/docs/reference/plugin-support.md`), then `make catalog-check`. Both run offline; the check validates catalogs, package layouts, probe references, and the freshness of the generated reference.

## Investigate nightly model drift

The daily **Harness Images** workflow runs two audits. The model discovery job runs `model-catalog-audit discover`, which uses only credential-free public evidence: it fetches public vendor pages and upstream source files that carry exact native identifiers, and never runs CLI listings, requires a vendor login, or guesses or retires model identifiers. A source that offers only display names or requires authentication is reported `unknown` with a warning while the usable inventories are still processed — a failed or unparseable source is a per-source finding, not a job failure. Discovery itself fails visibly only when no inventory is usable or a local catalog is invalid; other step failures are job or tool failures, not evidence. The job publishes a summary and a `model-catalog-audit-<run-id>` JSON/log artifact even when it fails, and edits no catalogs or baselines.

The separate documentation monitor runs `model-catalog-audit documentation`, prints the upstream documentation findings to the job summary and a `model-documentation-audit-<run-id>` artifact, and — unlike the other jobs, it holds `issues: write` permission — opens a tracking issue titled `Review upstream model documentation drift` on the first `source.evidence-changed` finding and updates that same issue while drift recurs. It edits no catalogs or baselines and cannot block or gate the model proposals below.

On the default branch, the **Propose model catalog drift PR** job downloads that JSON report — a missing report fails the job — and runs `model-catalog-audit propose`, which adds a `# TODO(model-catalog-drift)` stub for each missing model inventory ID that maps unambiguously to a provider already in the catalogs. Only actual additions to existing `modelpolicy/catalogs` files are publishable: the job validates the diff touches nothing else, runs the offline catalog tests, and only then pushes. A proposal with no open review pushes a fresh `automation/model-catalog-drift-<run>-<attempt>` branch and opens a pull request; an open bot-owned review is updated in place instead of duplicated, and a closed or merged review is left untouched while the fresh branch and PR take over. Stubs need verification before merge. Documentation-only drift, manual-entry candidates, and IDs without an unambiguous provider remain visible in the job summaries and audit artifact without opening a hash-only PR. The proposal never refreshes evidence baselines, including when it adds catalog stubs; update those manually only after reviewing the upstream change.

The proposal job authenticates with `GITHUB_TOKEN`, so its pull request does not trigger CI automatically: push a commit or close and reopen the PR to run checks. If a person has edited an open review's branch, the job preserves it and reports the handoff rather than force-updating the branch or opening a competing PR. Normal PR tests and `make model-catalog-check` remain offline.

To reproduce the proposal locally from a saved report, run `go run ./tools/model-catalog-audit propose < /tmp/model-catalog-report.json` from the repository root. It edits only catalogs with actionable additions and prints the proposal or evidence-only alert to stdout, leaving baseline bytes and metadata untouched.

The hashes describe different inputs: `catalog_sha256` fingerprints the local catalog file, while `observed_sha256` fingerprints the extracted upstream inventory or documentation. The baseline `sha256` records the last reviewed upstream fingerprint, not the catalog contents. Adding a model therefore changes the catalog hash without refreshing the baseline. Until someone reviews and acknowledges that source change, subsequent audits continue to report the same evidence drift, even if the missing model now has a mapping.

1. Reproduce the online audits from the repository root:

   ```sh
   go run ./tools/model-catalog-audit discover > /tmp/model-catalog-report.json
   go run ./tools/model-catalog-audit summary < /tmp/model-catalog-report.json
   go run ./tools/model-catalog-audit documentation > /tmp/documentation.md
   ```

   `discover` writes the inventory JSON even on source failures. Run `summary` even if discovery exits nonzero. For each `source.evidence-changed` finding in `/tmp/documentation.md`, `documentation` shows the reviewed hash on the left of the arrow and the observed hash on the right.

   For the full JSON report, run `go run ./tools/model-catalog-audit check > /tmp/model-catalog-check.json`. `check` writes the report before exiting nonzero for drift or unknown evidence. Pass `-cursor-models` with saved `agent models` output to include Cursor IDs. Without it, `check` reports `source.inventory-unparsed` for `cursor-models`.

2. Inspect each source's `status`, `findings`, and `observed` evidence. `catalog.model-missing` identifies upstream IDs needing resource-support review. `catalog.model-not-observed` does **not** prove retirement: current-model tables, rollout, and preview sources are incomplete. Review `catalog.family-pin-review` as an explicit conversion-policy decision, not permission to float exact model IDs. `catalog.family-pin-stale` reports a family pin older than the newest observed member of that family in the same source's inventory; treat it as a review signal, not an instruction to repin. `source.inventory-unparsed` marks an inventory source that yielded no parseable model list, so that source gets hash-change detection only. A source failure is `unknown`, never a passing freshness result.

3. Verify native resource acceptance before changing mappings, aliases, or reasoning support, then follow [Update a shipped model catalog](#update-a-shipped-model-catalog). Keep valid legacy IDs. If an inventory adapter overstates its scope, correct the adapter and its offline tests rather than deleting valid mappings to silence it.

4. For `source.evidence-changed`, review the selected evidence and source URL. After resolving the change, update that source's `checked` date and `sha256` in [`tools/model-catalog-audit/baselines.json`](../../tools/model-catalog-audit/baselines.json). Use the observed hash on the right of the arrow in `/tmp/documentation.md` or the same source's `observed_sha256` in `/tmp/model-catalog-check.json`. These baselines detect source changes; updating them does **not** suppress catalog inventory differences or attest that all shipped mappings are current. Each baseline's `checked` date records that source's last verified observation (initial baselines observe September 23, 2026; refreshed sources such as `factory-models` carry their newer date), not a refreshed catalog.

5. Run `go test ./tools/model-catalog-audit` and `make model-catalog-check`, then rerun the online audit. A pass means **no observed drift within the declared coverage**, not exhaustive vendor compatibility.

Read the report's coverage notes: Claude, Codex, Factory, and Gemini have exact-ID inventory adapters; Cursor takes its model inventory from captured `agent models` CLI output when supplied and otherwise watches display-name inventory and resource documentation, without guessing native IDs; Devin watches public model/resource documentation, which does not enumerate concrete IDs. Windsurf has no model-bearing resource surface in the shipped catalog and is explicitly not applicable. Source adapters and their scope live in [`tools/model-catalog-audit/sources.go`](../../tools/model-catalog-audit/sources.go). Separately, `go test ./pkg/harness-compilation/modelpolicy` checks a captured `devin models list --format json` snapshot so every non-Fusion Devin `model_uid` stays covered by a catalog entry.

Every model, hook, and tool catalog `evidence.refs` entry is bound to a monitored source with the exact same URL, and every monitored source is cited by its catalog. Model catalogs may also cite a commit-pinned upstream revision, which cannot change, or a repository document, which changes only through reviewed commits. Neither is monitored, and `go test ./tools/model-catalog-audit` lists them exactly. The live audit also refuses a model source its catalog does not cite. These checks establish three different things: the offline test proves evidence integrity, the online audit reports freshness of the monitored sources, and neither proves that a vendor's native loader or account accepts a given model.

## How to Consume This Library

### The only import you need

```go
import hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
```

The root package registers every built-in compiler and ingester, so this one
import is enough. Blank imports of `compile/<target>` or `ingest/<target>` are
not needed and are not part of the public contract. To check the wiring at
startup and fail fast, call `hcc.ValidateTargetRegistrations()`.

### Per-resource loaders

```go
skill, err     := hcc.LoadSkill(src, "skills/my-skill")       // *hcc.Skill
command, err   := hcc.LoadCommand(src, "commands/my-cmd.md")  // *hcc.Command
subagent, err  := hcc.LoadSubagent(src, "agents/my-agent.md") // *hcc.Subagent
hooks, diags, err := hcc.LoadHooks(src, "hooks/hooks.json")   // []*hcc.Hook
servers, err   := hcc.LoadMcpServers(src, ".mcp.json")        // []*hcc.McpServer
```

`LoadHooks` also returns diagnostics. Flattening `hooks.json` loses information
for hook types other than `command` (`http`, `prompt`, `agent`), and each of
those produces a warning instead of an error. The library does not drop them
without reporting it.

### Per-skill compilation (agent-marketplace pattern)

```go
// For each registry skill × enabled harness target:
skill, _ := hcc.LoadSkill(registryFS, skillDir)
result, _ := hcc.Compile(skill, hcc.TargetFactory)
report, _ := hcc.Materialize(result, "/path/to/.factory/skills",
    hcc.WithWriteMode(hcc.WriteModeSync))
```

### Bundle compilation (entire Claude-plugin directory)

```go
result, _ := hcc.CompileBundle(os.DirFS("my-plugin"), hcc.TargetCursor)
report, err := hcc.Materialize(result, "/output/dir",
    hcc.WithWriteMode(hcc.WriteModeOverwrite))
```

### Bundle error contract

Errors suppress output one resource at a time, never for the whole bundle. A
resource that emits an error diagnostic contributes no artifacts: none of its
own files, and none of its fragments of a shared aggregate file such as
`hooks.v1.json`, `mcp_config.json`, or `plugin.json`. Every other resource is
compiled and published as usual, so one tool restriction that a target cannot
represent does not empty the whole output.

The run still counts as a failure. `Result.HasErrors()` reports it, and
`Result.Skipped` names the resources that lost their output (identity and
diagnostic codes only, never resource content). `Materialize` writes the valid
artifacts and returns both a `WriteReport` with `Partial` set and an error
wrapping `ErrPartialResult`:

```go
report, err := hcc.Materialize(result, "/output/dir")
if report != nil {
    print(report) // what actually reached disk, partial or not
}
if errors.Is(err, hcc.ErrPartialResult) {
    return err // valid resources were written; exit non-zero
}
if err != nil {
    return err // non-partial failure; earlier renames or removals may have left partial disk changes
}
```

A partial result never prunes, and `WriteReport.PruneSuppressed` records that.
To a stale-file scan, a resource skipped in this run looks the same as a removed
one, so pruning would delete output that the previous clean run wrote.

Bundle artifact-path conflicts are the only error codes that cannot be traced to
one resource. They suppress both named producers as whole resources. See
[`diag/codes.md`](diag/codes.md#what-an-error-suppresses).

### Targets

| Target | Constant | Install root |
|---|---|---|
| Claude Code | `TargetClaude` | Plugin directory (sibling of `.claude-plugin/`) |
| Factory Droid | `TargetFactory` | Plugin directory (sibling of `.factory-plugin/`) |
| Cursor | `TargetCursor` | Plugin directory (sibling of `.cursor-plugin/`) |
| Windsurf | `TargetWindsurf` | Workspace root (`artifacts live under .windsurf/`) |
| Gemini CLI | `TargetGemini` | Extension directory (`gemini-extension.json` at root) |
| Devin CLI | `TargetDevin` | Project `.devin/`; user `~/.config/devin/` |
| Codex | `TargetCodex` | Partitioned: `.agents/` skills plus `.codex/` configuration; the consumer resolves scope and `CODEX_HOME` |
| OpenCode | `TargetOpenCode` | Project `.opencode/`; machine XDG `opencode/`; native MCP file resolved by the consumer |

[`target/target.go`](target/target.go) is the authoritative declaration of
every target: its identity, label, both roots, and its compiler, ingester,
conversion, and UI capabilities. Read targets from it instead of hardcoding a
list. `ValidateTargetRegistrations()` checks the registry and the actual
compiler and ingester registrations against each other in both directions.

OpenCode, Codex, Devin, and Claude register a validated topology descriptor in
[`target/native_layout.go`](target/native_layout.go). The descriptor does not
depend on scope. It lists the target's partitions, the resource path pattern for
each kind, and the shared aggregate file each kind merges into at each scope.
An aggregate that varies by scope declares a different file per scope, such as
Devin's project `hooks.v1.json` and the `hooks` member of its user
`config.json`. `ValidateTargetRegistrations()` validates every declared layout
at the same point, and rejects a partitioned-root target that registers no
layout.

Devin-specific notes:

- Scope matters. `WithScope` selects project or user scope, and project is the
  default. Hooks compile to `hooks.v1.json` at project scope and to the `hooks`
  member of `config.json` at user scope. `mcp_config.json` has the same relative
  path in both scopes.
- A Devin command compiles to a skill directory (`skills/<name>/SKILL.md`)
  marked `x-agent-marketplace-kind: command`, and the Devin ingester reads that
  marker back to restore the resource as a command. A skill and a command with
  the same name therefore collide on one path. The library reports this as a
  bundle conflict instead of letting one of them win.
- Ingestion reads exactly one explicit root. A workspace `.devin` directory is
  autodetected and preferred over every compatibility layout. A direct user root
  (`skills/`, `agents/`, `config.json`, `mcp_config.json` at top level) is never
  autodetected; select it with an explicit source harness. The ingester never
  walks ancestors or nested `.devin` directories.
- A round trip preserves meaning, not bytes. Every case that cannot be reversed
  is declared in the loss matrix.
- Rules are out of scope for this target. They produce a stable
  `rule.devin.unsupported` warning, emit no artifact, and leave the run clean.
  This is a scope decision and not a Devin limitation: Devin 3000.3.27 does
  discover `.devin/rules/<name>.md`, even though `devin rules paths` does not
  list it. See `diag/codes.md`.

Codex-specific notes:

- One compilation result emits paths in both partitions: skills and converted
  commands at `.agents/skills/<name>/SKILL.md`, subagents at
  `.codex/agents/<name>.toml`, hooks at `.codex/hooks.json`, and MCP servers as
  `[mcp_servers.<name>]` tables in `.codex/config.toml`. Commands carry
  `x-agent-marketplace-kind: command` so the ingester can restore them as
  commands.
- The ingester detects a `.codex` workspace and then reads the sibling
  `.agents/skills`. Other agents share the `.agents/skills` layout, so that
  directory alone is never autodetected as Codex. Callers can still select
  `TargetCodex` explicitly.
- Hook and MCP artifacts use `ReconciliationPolicy.Mode == ReconciliationExternal`.
  They are shared native files, so the consumer that owns them must reconcile
  their entries. Generic `Materialize` refuses these artifacts instead of
  overwriting the file. Rules and `AGENTS.md` generation are out of scope.
  Deprecated `.codex/prompts/*.md` files are read as commands during ingestion
  and are never emitted.
- The supported native schema was checked on 2026-08-19 against the official
  Codex documentation for [skills](https://developers.openai.com/codex/skills),
  [subagents](https://developers.openai.com/codex/subagents),
  [hooks](https://developers.openai.com/codex/hooks), and
  [MCP](https://developers.openai.com/codex/mcp), plus the
  [config reference](https://developers.openai.com/codex/config-file/config-reference)
  for `oauth_resource`. The Codex compiler and ingester tests and the 8×8 matrix
  pin the exact fixture outcomes and losses; see
  [`field-matrix.md`](field-matrix.md) and [`diag/codes.md`](diag/codes.md).

### Materialize options

These `WriteOption` values control how `Materialize` writes to disk:

- `WithWriteMode(WriteModeFailIfExists)`: the default; returns an error if an output file already exists
- `WithWriteMode(WriteModeOverwrite)`: overwrites existing files
- `WithWriteMode(WriteModeSync)`: overwrites existing files and prunes stale ones
- `WithPruneStale(true)`: removes files in the output directory that are absent from the result
- `WithDryRun()`: reports planned writes without performing any I/O

### Compile options

These `Option` values are passed to `Compile`, `CompileBundle`, or `Convert`:

- `WithScope(scope)`: selects project or user scope for targets whose layout depends on it
- `WithPluginRoot(path)`: sets the literal plugin root used by targets that expand `${CLAUDE_PLUGIN_ROOT}` at compile time
- `WithModelOverride(map)`: overrides entries in the model mapping table

### Golden-file testing

```bash
# Run golden tests
go test -run TestGolden ./...

# Refresh golden files
UPDATE_GOLDEN=1 go test -run TestGolden ./...
```

## Status

v0.x. The 8×8 translation matrix and the core API are implemented. The design document lists the deferred items.

OpenCode-specific notes:

- Skills, commands, and agents use native plural directories. Ingestion also accepts
  singular aliases, with the plural path winning for the same filename. Detection
  requires `.opencode`; explicit ingestion also accepts a native config directory.
- MCP fragments use typed external ownership policy. Consumers resolve the actual
  JSON/JSONC file and reconcile only entries proven owned; OpenCode permits trailing
  commas without changing the default JSONC parser behavior for other callers.
- Native sidecars preserve command selections, agent permission order and empty
  policies, tool controls, MCP reference intent, authentication, and timeout fields.
  Conversion to another target rejects unrepresentable execution semantics.
- Hooks emit data declarations plus a fixed dependency-free adapter. Arbitrary
  executable source plugins are diagnosed without loading them. See the
  [OpenCode compatibility note](../../docs/harness-validation/opencode.md).
