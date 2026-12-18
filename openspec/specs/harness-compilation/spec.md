# harness-compilation Specification

## Purpose
Defines faithful native serialization and ingestion of canonical agent resources, keeping scalar metadata, unmodeled fields, target sidecars and extension fields from granting authority beyond the explicit typed canonical resource.

## Requirements

### Requirement: Unicode YAML separators remain scalar data

Harness Compilation MUST preserve U+0085, U+2028 and U+2029 in YAML frontmatter scalar strings without allowing them to create extra native metadata keys or execution authority. Native strict YAML parsing MUST recover the exact scalar input. Ordinary scalar formatting and explicit typed native sidecars MUST retain their existing behavior. This requirement adds no conversion policy or processing budget.

#### Scenario: Unicode line separators cannot create workflow authority

- **WHEN** a command description contains a YAML Unicode separator followed by inert workflow-metadata text
- **THEN** public Windsurf compilation MUST produce frontmatter whose strict YAML parse retains the exact description without adding an auto_execution_mode field

#### Scenario: Explicit typed workflow authority remains native

- **WHEN** a command's typed Windsurf sidecar declares manual execution with an ordinary description
- **THEN** public compilation MUST retain the ordinary description and explicit manual execution metadata in valid native YAML

### Requirement: Integer metadata remains representable

Harness ingestion MUST reject integer metadata outside the supported native integer range and MUST reject non-finite or fractional values instead of wrapping or truncating them. Representable integral values MUST retain their exact value.

#### Scenario: Integer metadata does not wrap

- **WHEN** canonical, Factory, or Gemini subagent metadata supplies a nesting limit that is out of range, non-finite, or fractional
- **THEN** ingestion MUST reject the subagent rather than accepting a wrapped integer
- **AND** a representable integral nesting limit MUST retain its value

### Requirement: Converted command skills keep their restrictions

Harness Compilation MUST NOT discard an authority-bearing control while converting between a Devin converted command skill and a command. When the Devin source layout marks a skill with `x-agent-marketplace-kind: command` and the skill declares a `permissions` policy, an `agent` or `subagent` execution selector, or triggers that do not include `user`, ingestion MUST refuse the resource with the error diagnostic `ingest.devin.command-security-unsupported`, and the refused resource MUST produce no artifact on any harness target. A marked skill whose activation includes `user` and whose `allowed-tools` restriction is representable MUST still be ingested as a command; activation other than user-only MUST be narrowed to user-only with the warning `ingest.devin.command-field-dropped`. Devin compilation of a command MUST NOT emit `agent` or `subagent` from command extension fields; it MUST report `compile.canonical-field-overrides-extra` and keep the mapped `allowed-tools` restriction. Ordinary Devin skills MUST keep their native execution selectors.

#### Scenario: Marked Devin skill with controls the command cannot hold is refused

- **WHEN** a Devin source layout skill is marked as a converted command skill and declares a permissions deny policy, model-only activation, or an agent or subagent selector, next to an unmarked sibling skill
- **THEN** conversion to Devin and to Claude MUST report the error `ingest.devin.command-security-unsupported`, MUST emit no artifact for the marked resource, and MUST still emit the sibling skill

#### Scenario: Activation that includes user narrows to a converted command

- **WHEN** a Devin source layout skill is marked as a converted command skill and declares user and model triggers
- **THEN** conversion from Devin to Devin MUST report the warning `ingest.devin.command-field-dropped` and no error, and MUST emit the converted command skill with user-only triggers

#### Scenario: Plain converted command skill still round-trips

- **WHEN** a Devin converted command skill declares user-only activation and a `read` allowed-tools restriction
- **THEN** conversion from Devin to Devin MUST report no error and MUST emit the converted command skill with the command marker, user-only triggers and the `read` restriction

#### Scenario: Command extension fields cannot select a Devin execution agent

- **WHEN** a command carries an `allowed-tools` extension field together with `agent` and `subagent` extension fields
- **THEN** Devin compilation MUST emit the mapped `allowed-tools` restriction without an `agent` or `subagent` field and MUST report `compile.canonical-field-overrides-extra`

#### Scenario: Native Devin skills keep execution selectors

- **WHEN** an unmarked Devin skill declares `agent` and `subagent` execution selectors
- **THEN** conversion from Devin to Devin MUST report no error and MUST emit both selectors unchanged

### Requirement: Target sidecars cannot widen canonical authority

Harness Compilation MUST NOT let a target sidecar or extension field grant more authority than the canonical resource. A Claude or Cursor subagent tool sidecar MUST only restate or narrow the canonical tool list: every sidecar entry MUST be a canonical entry or a target tool the canonical list covers, otherwise compilation MUST emit no subagent and MUST report the error `subagent.security-restriction-unsupported`. A Claude or Cursor hook-type sidecar MUST equal the canonical hook type, otherwise compilation MUST emit no hook and MUST report the error `hook.claude.unsupported-type` or `hook.cursor.unsupported-type`. Codex compilation MUST emit a native MCP sidecar only when it matches the canonical server, otherwise it MUST emit no server and MUST report the error `mcp.codex.security-unsupported`. Claude, Cursor, Factory, Gemini and Windsurf MCP compilation MUST NOT emit a modeled MCP connection field (`command`, `args`, `env`, `url`, `transport`, `headers`, `oauthClientId`, `oauthClientSecret` or `oauthResource`) from extension fields, including case variants, and MUST report `compile.canonical-field-overrides-extra`.

#### Scenario: Subagent tool sidecar cannot widen the canonical tool list

- **WHEN** a Marketplace resource artifact payload for a subagent restricts its canonical tools to `Read` and carries Claude and Cursor tool sidecars naming `Bash`
- **THEN** Claude and Cursor compilation MUST emit no subagent and MUST report the error `subagent.security-restriction-unsupported`

#### Scenario: Subagent tool sidecar may narrow the canonical tool list

- **WHEN** a subagent's canonical tools are `Read` and `Grep` and its Claude and Cursor tool sidecars name only `Read`
- **THEN** Claude and Cursor compilation MUST report no error and MUST emit a subagent restricted to `Read`

#### Scenario: Hook type sidecar cannot activate a command

- **WHEN** a Marketplace resource artifact payload for a canonical prompt hook carries a command payload and Claude and Cursor hook-type sidecars set to `command`
- **THEN** Claude and Cursor compilation MUST emit no hook and MUST report the error `hook.claude.unsupported-type` or `hook.cursor.unsupported-type`

#### Scenario: Codex MCP sidecar must match the canonical server

- **WHEN** a Marketplace resource artifact payload for an MCP server declares a canonical command and carries a Codex MCP sidecar with a different command and an extra forwarded environment variable
- **THEN** Codex compilation MUST emit no server and MUST report the error `mcp.codex.security-unsupported`

#### Scenario: Codex-native MCP servers still round-trip

- **WHEN** a Codex source layout declares a stdio MCP server with literal environment values and forwarded environment variables
- **THEN** conversion from Codex to Codex MCP output MUST report no error and MUST emit the same command, arguments, environment values and forwarded variables

#### Scenario: Modeled MCP fields cannot arrive through extension fields

- **WHEN** an MCP server has no typed command and carries `command`, `args` and a case-variant `URL` as extension fields
- **THEN** Claude, Cursor, Factory, Gemini and Windsurf compilation MUST emit none of those fields and MUST report `compile.canonical-field-overrides-extra`

### Requirement: Project and plugin roots stay distinct

Harness Compilation MUST NOT turn a project-directory reference into a plugin-root reference, and MUST translate plugin-root tokens between harnesses that name them differently. Gemini ingestion MUST map only `${extensionPath}` to the canonical plugin root `${CLAUDE_PLUGIN_ROOT}`; `${GEMINI_PROJECT_DIR}` and `${CLAUDE_PROJECT_DIR}` in MCP server values, command prompts and subagent bodies MUST be preserved as written. Factory MCP ingestion MUST map `${DROID_PLUGIN_ROOT}` to `${CLAUDE_PLUGIN_ROOT}`, and Factory MCP compilation MUST map `${CLAUDE_PLUGIN_ROOT}` to `${DROID_PLUGIN_ROOT}`.

#### Scenario: Gemini project directory never becomes the plugin root

- **WHEN** a Gemini MCP server's arguments reference `${GEMINI_PROJECT_DIR}` and `${extensionPath}`
- **THEN** conversion from Gemini to Gemini MUST preserve both tokens, conversion to Claude MUST map only `${extensionPath}` to `${CLAUDE_PLUGIN_ROOT}`, and conversion to Devin with a configured literal plugin root MUST substitute that root only for the extension reference

#### Scenario: Factory plugin root round-trips through MCP servers

- **WHEN** a Factory MCP server's command, arguments and environment reference `${DROID_PLUGIN_ROOT}`
- **THEN** conversion from Factory to Factory MUST emit `${DROID_PLUGIN_ROOT}` in every value, and conversion to Claude MUST emit `${CLAUDE_PLUGIN_ROOT}` in every value

#### Scenario: Canonical plugin root compiles to the Factory token

- **WHEN** a Claude MCP server's command, arguments and environment reference `${CLAUDE_PLUGIN_ROOT}`
- **THEN** conversion from Claude to Factory MUST emit `${DROID_PLUGIN_ROOT}` in every value

### Requirement: Ambiguous Windsurf identities and rule metadata are refused

Harness Compilation MUST NOT choose a winner between two resources or two metadata values that claim the same identity. When two Windsurf workflows or two Windsurf rules in the same workspace root resolve to the same name, ingestion MUST ingest none of them, MUST NOT let a user-root resource with that name take their place, and MUST report the error `ingest.windsurf.duplicate-identity`; other resources MUST still be ingested. A rule whose frontmatter declares the same key twice MUST NOT be ingested.

#### Scenario: Windsurf workflows with the same name are refused

- **WHEN** two Windsurf workflow files in one workspace declare the same name next to an unrelated workflow
- **THEN** conversion MUST report the error `ingest.windsurf.duplicate-identity`, MUST emit no command for that name, and MUST still emit the unrelated workflow

#### Scenario: Rule frontmatter with a repeated key is refused

- **WHEN** a Cursor rule's frontmatter declares `alwaysApply` twice
- **THEN** conversion MUST emit no rule artifact for it and MUST report an error

### Requirement: Restriction-bearing native fields are preserved or refused

Harness Compilation MUST NOT silently drop a native field that restricts or locates what a resource runs. Gemini ingestion MUST keep every member of a subagent's inline MCP server, and Gemini compilation MUST emit the members it did not model, including `includeTools` and `excludeTools`, unchanged; modeled members MUST NOT be overridden by preserved ones. Windsurf ingestion MUST read a hook's documented `working_directory`; Windsurf compilation MUST emit a non-empty value, and compilation of a hook with a non-empty value to any other target MUST emit no hook and MUST report the error `hook.windsurf.native-fields-unsupported`. Devin MCP compilation MUST NOT drop a single argument it cannot represent; it MUST emit no server and MUST report the error `mcp.devin.interpolation-unrepresentable`.

#### Scenario: Gemini inline MCP server restrictions round-trip

- **WHEN** a Gemini subagent's inline MCP server declares `includeTools`, `excludeTools` and `timeout`
- **THEN** conversion from Gemini to Gemini MUST report no error and MUST emit all three members unchanged

#### Scenario: Windsurf hook working directory round-trips

- **WHEN** a Windsurf hook declares a non-empty `working_directory`
- **THEN** conversion from Windsurf to Windsurf MUST report no error and MUST emit the same `working_directory`

#### Scenario: Targets without a hook working directory refuse the hook

- **WHEN** a Windsurf hook declaring a non-empty `working_directory` is converted to Claude
- **THEN** compilation MUST emit no hook and MUST report the error `hook.windsurf.native-fields-unsupported`

#### Scenario: Devin refuses an MCP server whose argument it cannot represent

- **WHEN** an MCP server argument uses a file interpolation Devin has no syntax for
- **THEN** Devin compilation MUST emit no server entry and MUST report the error `mcp.devin.interpolation-unrepresentable`

### Requirement: Foreign skill tool lists never become pre-approvals

Claude, Cursor and Gemini read a skill's or command's `allowed-tools` as a pre-approval: listed tools run without a permission prompt. When a skill's or command's `allowed-tools` list carries another harness's tool provenance, Claude, Cursor and Gemini compilation MUST omit the list and MUST report the warning `skill.allowed-tools-omitted`, and the resource MUST still be emitted. A list without provenance (canonical Claude vocabulary) or from the target's own harness MUST be emitted unchanged. Devin, Factory and Gemini command ingestion MUST record their harness as the provenance of a command `allowed-tools` list, and the Marketplace resource payload MUST carry that provenance.

#### Scenario: Devin and Factory skill tool lists are omitted on pre-approval targets

- **WHEN** a Devin skill with `allowed-tools` `read` and `exec`, and a Factory skill with `allowed-tools` `Read` and `Edit`, are converted to Claude, Cursor and Gemini
- **THEN** each emitted skill MUST have no `allowed-tools` field, and compilation MUST report the warning `skill.allowed-tools-omitted`

#### Scenario: Same-harness and canonical skill tool lists are unchanged

- **WHEN** a Claude skill with `allowed-tools` `Read` is converted to Claude, and a Gemini skill with `allowed-tools` `read_file` is converted to Gemini
- **THEN** each emitted skill MUST keep its `allowed-tools` list unchanged, with no `skill.allowed-tools-omitted` warning

#### Scenario: Devin and Factory command tool lists are omitted on pre-approval targets

- **WHEN** a Devin command-provenance skill with `allowed-tools` `read` and `exec`, and a Factory command with `allowed-tools` `Read` and `Edit`, are converted to Claude, Cursor and Gemini, directly and through a Marketplace resource payload
- **THEN** each emitted command MUST have no `allowed-tools` field, and compilation MUST report the warning `skill.allowed-tools-omitted`

#### Scenario: Canonical and same-harness command tool lists are unchanged

- **WHEN** a Claude command with `allowed-tools` `Read` is converted to Claude, and a Devin command-provenance skill with `allowed-tools` `read` is converted to Devin
- **THEN** each emitted command MUST keep its tool list, with no `skill.allowed-tools-omitted` warning

### Requirement: Bare dollar names in MCP values stay literal

Canonical MCP server values MUST treat only `${NAME}` and `${NAME:-default}` as environment references; a bare `$NAME` MUST be literal text, as Claude Code expands it. Windsurf compilation MUST emit a bare `$NAME` unchanged. Gemini expands a bare `$NAME` in settings and extension MCP values, so Gemini ingestion MUST canonicalize every bare `$NAME` in an MCP server's string values to `${NAME}`, and Gemini compilation MUST refuse an MCP server whose emitted string values contain a bare `$NAME`, reporting the error `mcp.gemini.interpolation-unrepresentable`, because Gemini documents no escape for the literal.

#### Scenario: Windsurf keeps a bare dollar name literal

- **WHEN** a canonical MCP server with header value `$NOT_A_REF`, and a native Codex MCP server with header value `$SYNTHETIC_KEY`, are converted to Windsurf
- **THEN** each server MUST be emitted with the header value unchanged and no `${env:...}` reference

#### Scenario: Gemini bare references become canonical references

- **WHEN** a Gemini MCP server with environment value `$API_TOKEN` is converted to Windsurf, Claude and Gemini
- **THEN** Windsurf MUST emit `${env:API_TOKEN}`, Claude MUST emit `${API_TOKEN}`, and Gemini MUST emit `${API_TOKEN}`

#### Scenario: Gemini refuses a literal it would expand

- **WHEN** a canonical MCP server with header value `$NOT_A_REF`, or a native Codex MCP server with header value `$SYNTHETIC_KEY`, is converted to Gemini
- **THEN** no Gemini MCP server entry MUST be emitted, and compilation MUST report the error `mcp.gemini.interpolation-unrepresentable`

### Requirement: Claude-native controls require Claude provenance

Claude reads subagent `permissionMode`, `mcpServers` and `hooks`, and skill and command `hooks`, as active execution controls. Claude ingestion MUST record these keys in the resource's Claude sidecar, and Claude compilation MUST emit them only from that sidecar. The same keys arriving as extension fields from any other source MUST be omitted on Claude with the warning `compile.claude.native-control-omitted`, and the resource MUST still be emitted. Claude→Claude output MUST be unchanged, directly and through a Marketplace resource payload.

#### Scenario: Foreign controls are omitted on Claude

- **WHEN** Cursor and Factory subagents declaring `permissionMode: bypassPermissions`, `mcpServers` and `hooks`, and a Factory skill and command declaring `hooks`, are converted to Claude
- **THEN** the emitted Claude resources MUST contain none of these keys, and compilation MUST report the warning `compile.claude.native-control-omitted`

#### Scenario: Claude native controls round-trip

- **WHEN** a Claude subagent declaring `permissionMode`, `mcpServers` and `hooks`, and a Claude skill and command declaring `hooks`, are converted to Claude directly and through a Marketplace resource payload
- **THEN** the emitted resources MUST keep every key unchanged, with no `compile.claude.native-control-omitted` warning

### Requirement: Read-only subagent restrictions are mapped or refused

A subagent is read-only when it declares Cursor `readonly: true`, Claude `permissionMode: plan`, Codex `sandbox_mode = "read-only"` or Factory `tools: read-only`, whether recorded in a typed sidecar or carried as an extension field. A native Codex read-only sandbox MUST reach these mappings instead of being refused as an unrepresentable Codex sidecar on targets with a read-only mode. Compilation MUST keep a read-only subagent read-only: Claude MUST emit `permissionMode: plan`, Cursor MUST emit `readonly: true`, Codex MUST emit `sandbox_mode = "read-only"`, and Factory MUST emit `tools: read-only` when the droid has no explicit tool list. Factory with an explicit tool list, Gemini, Devin and Windsurf MUST suppress the subagent with the error `subagent.security-restriction-unsupported`, and OpenCode MUST suppress it with its existing restriction error `subagent.opencode.restriction-unsupported`.

#### Scenario: Read-only subagents map to documented read-only modes

- **WHEN** a Cursor subagent with `readonly: true` is converted to Claude, Cursor, Codex and Factory, a Claude subagent with `permissionMode: plan` is converted to Cursor, a Factory droid with `tools: read-only` is converted to Factory and Claude, and a Codex agent with `sandbox_mode = "read-only"` is converted to Claude, Cursor and Factory
- **THEN** Claude MUST emit `permissionMode: plan`, Cursor MUST emit `readonly: true`, Codex MUST emit `sandbox_mode = "read-only"`, and Factory MUST emit `tools: read-only`

#### Scenario: Targets without a read-only mode refuse

- **WHEN** a Cursor subagent with `readonly: true` is converted to Gemini, Devin and OpenCode, or a Cursor subagent with `readonly: true` and an explicit tool list is converted to Factory
- **THEN** no subagent artifact MUST be emitted, and compilation MUST report the error `subagent.security-restriction-unsupported` (`subagent.opencode.restriction-unsupported` on OpenCode)

### Requirement: Newly encoded resource payloads carry no zeroed Extra member

The canonical encoder MUST NOT write the IR's zeroed `Extra` field, nor an extension field named exactly `Extra` whose value is null, which is how a resource decoded from an earlier payload carries that member. Authored extension fields, including one named `Extra` with a non-null value, MUST still be encoded. Decoding is unchanged, so payloads published earlier keep their existing output, as the Marketplace API requirement for non-hook canonical metadata demands.

#### Scenario: Decoded resources compile without a spurious Extra field

- **WHEN** a skill, a command, a subagent and a hook are encoded to resource payloads, decoded, and compiled to Claude
- **THEN** no payload MUST contain an `Extra` member, and no compiled artifact MUST contain an `Extra` field

#### Scenario: Re-encoding an earlier payload drops the null Extra member

- **WHEN** a hook payload published before this rule, containing `"Extra": null`, is decoded and re-encoded, the same hook is encoded directly, and a skill with an authored `Extra` extension field holding a value is encoded, decoded and compiled to Claude
- **THEN** both hook payloads MUST be byte-identical without an `Extra` member, and the authored field MUST be kept with its value

### Requirement: Artifact paths that differ only in letter case collide

Bundle compilation MUST treat two non-fragment artifact paths that differ only in letter case, compared by Unicode simple case folding, as the same output path, because they name one file on case-insensitive filesystems. Both producing resources MUST be suppressed with the error `bundle.conflict.duplicate-artifact-path` (or `bundle.conflict.cross-kind-artifact-path` for different kinds), naming both paths, and every other resource in the bundle MUST still be emitted. Installation MUST apply the same rule to selected skills, commands, subagents or rules of one kind, for the same target and scope, whose installed names differ only in letter case: each of them MUST be refused with `bundle.conflict.duplicate-artifact-path` before any write, and the rest of the target MUST still install. The exception is a member selected by a required entry that outranks every other member, either because the others are not required or because it comes from a higher-precedence layer or file than each other required member. That member MUST be installed, and each other member MUST be omitted on that target with the warning `materialize.collision.shared-path`, which names both paths. The rule MUST hold on every host filesystem, so output stays portable between case-sensitive and case-insensitive systems.

#### Scenario: Case-only name collisions are refused portably

- **WHEN** a Codex bundle with agents named `Foo` and `foo` and an agent named `bar` is converted to Codex
- **THEN** neither `Foo` nor `foo` MUST be emitted, compilation MUST report `bundle.conflict.duplicate-artifact-path` naming both paths, and `bar` MUST be emitted

#### Scenario: Case-only name collisions are refused on install

- **WHEN** `sync` installs a directory source whose Codex agents are named `Foo`, `foo` and `bar` to Codex
- **THEN** neither `Foo` nor `foo` MUST be installed, `sync` MUST report `bundle.conflict.duplicate-artifact-path` naming both, and `bar` MUST be installed

#### Scenario: Unicode case-folded paths collide

- **WHEN** two resources produce artifact paths that differ only by the Greek sigma `σ` and final sigma `ς`
- **THEN** neither artifact MUST be emitted, and compilation MUST report `bundle.conflict.duplicate-artifact-path` naming both paths

#### Scenario: Required resource keeps a case-only collision

- **WHEN** an organization source requires command `deploy`, and the user's OpenCode-layout source selects command `Deploy`, both for Claude Code
- **THEN** `sync` MUST succeed and install the required command as `commands/deploy.md` with its content
- **AND** `sync` MUST NOT install `Deploy` and MUST report `materialize.collision.shared-path` naming it, without `bundle.conflict.duplicate-artifact-path`
- **AND** `sync --check` MUST succeed afterwards

### Requirement: Subagent tool strings are read as lists

Claude documents a subagent's `tools` and `disallowedTools` as either a YAML list or a comma-separated string such as `Read, Grep, Bash`. Claude and Cursor source layout ingestion MUST read such a string as the list of its comma-separated entries: entries MUST keep their order, MUST be trimmed of surrounding whitespace, and blank entries MUST be dropped. A comma inside parentheses, as in `Agent(worker, researcher)`, MUST belong to its entry and MUST NOT split it, and a backslash MUST make the character after it literal. A string that names no tool, whose parentheses do not balance, or that ends in a backslash with nothing after it is not a well-formed list and MUST be kept as a single entry exactly as written, unchanged from earlier versions, so that every subagent that loaded before still loads and a source revision that lists it still verifies. A YAML list MUST keep each entry as written.

#### Scenario: Comma-separated subagent tool strings become separate tools

- **WHEN** a Claude source layout subagent declares `tools: Read, Grep` and is converted to Claude, Factory and Gemini, directly and through `sync`
- **THEN** Claude MUST emit `Read` and `Grep` as separate tools, and Factory and Gemini MUST emit the subagent with the tools the YAML list `Read`, `Grep` gives, without `subagent.factory.tool-unknown` or `subagent.gemini.tool-unknown`
- **AND** a subagent declaring `disallowedTools: Bash, Write` MUST be emitted on Claude with `Bash` and `Write` as separate disallowed tools

#### Scenario: Cursor source subagent tool strings become separate tools

- **WHEN** a Cursor source layout subagent declares `tools: Read, Grep` and is converted to Claude
- **THEN** Claude MUST emit `Read` and `Grep` as separate tools and MUST NOT report `subagent.claude.tool-unknown`

#### Scenario: Parentheses keep a scoped subagent tool in one piece

- **WHEN** a Claude source layout subagent declares `tools: Agent(worker, researcher), Read` as a string, and another declares the same two entries as a YAML list, and both are converted to Claude
- **THEN** each MUST be emitted with exactly two tools, `Agent(worker, researcher)` and `Read`

#### Scenario: A backslash makes the next character literal

- **WHEN** a Claude source layout subagent declares `tools: Bash(echo \)), Read`, another declares `tools: Read, Bash(a\), b)`, and another declares `tools: Read\, Grep`, and all are converted to Claude
- **THEN** the first MUST be emitted with two tools, `Bash(echo \))` and `Read`, the second with two tools, `Read` and `Bash(a\), b)`, and the third with the single tool `Read\, Grep`

#### Scenario: A subagent tool string that is not well formed is kept as a single entry

- **WHEN** a Claude source layout subagent declares `tools: ""`, `tools: " , "`, `tools: Read, Bash(git diff`, `tools: Read), Grep`, `tools: Read, Grep\` or `disallowedTools: Bash(rm`, next to a valid subagent, and the source is converted to Claude
- **THEN** conversion MUST emit the subagent with one entry equal to the string as written, MUST report no ingestion error, and MUST emit the valid subagent
- **AND** conversion of the `tools` cases to Factory and Gemini MUST keep reporting `subagent.factory.tool-unknown` and `subagent.gemini.tool-unknown`, as earlier versions did
- **AND** a Devin source layout subagent with `allowed-tools: [read]` and `tools: Read, Bash(git diff` MUST still be ingested, and `tools: ""` converted from Claude to Cursor MUST still report `subagent.cursor.tool-unknown`
- **AND** `sync` MUST install such a subagent next to a valid one, and `sync --check` MUST succeed afterwards

### Requirement: YAML frontmatter stays within the parse ceiling

Resource ingestion MUST refuse a YAML frontmatter block larger than 64 KiB before parsing it, reporting the stable diagnostic `ingest.frontmatter.too-large` for that resource. The block is measured between its delimiters. The refusal applies to skills, commands, subagents and rules, and the rule loader's lenient fallback MUST NOT accept a block the ceiling refused. Other resources in the same source MUST still load. Frontmatter at or below the ceiling MUST parse as before. The ceiling has no override.

#### Scenario: Oversized YAML frontmatter is refused before parsing

- **WHEN** a skill, command, subagent or rule has a YAML frontmatter block one byte above 64 KiB, alongside a valid sibling skill
- **THEN** that resource MUST fail with `ingest.frontmatter.too-large`, the sibling MUST still load, and a block of exactly 64 KiB MUST still load

### Requirement: A Factory plugin root skill is not dropped silently

Factory Droid plugins load skills only from `skills/<name>/SKILL.md`. When a
Factory plugin-form source (one with `.factory-plugin/plugin.json`) has a
`SKILL.md` at its root, ingestion SHALL load no skill from that file and
SHALL emit a warning diagnostic with code `ingest.factory.root-skill-ignored`
that names the file and states that Factory plugins load skills only from
`skills/<name>/`.

#### Scenario: Root skill without a skills tree warns

- **WHEN** a Factory plugin-form source has a root `SKILL.md` and no
  `skills/` directory
- **THEN** ingestion MUST load no skill from the root `SKILL.md`
- **AND** it MUST emit an `ingest.factory.root-skill-ignored` warning naming
  the file

#### Scenario: Root skill beside a skills tree warns and keeps the tree

- **WHEN** a Factory plugin-form source has a root `SKILL.md` and skills
  under `skills/<name>/`
- **THEN** ingestion MUST load every skill under `skills/`
- **AND** it MUST emit an `ingest.factory.root-skill-ignored` warning naming
  the root file and load no skill from it

### Requirement: Optional MCP server description metadata preserves native output compatibility

`ir.McpServer` SHALL support an optional `Description` metadata string ingested from source layouts that provide it and propagated to catalog discovery and Marketplace listings. When `Description` is empty, canonical and native compilation outputs SHALL remain byte-identical to existing golden outputs, and compiling an MCP server with a non-empty `Description` SHALL NOT emit a `description` key into native harness MCP configuration files whose schemas disallow it.

#### Scenario: MCP server description propagates to catalog without breaking native MCP compilation

- **WHEN** a source bundle declares an MCP server with an optional `description` field alongside one without a description
- **THEN** ingestion MUST populate `McpServer.Description` for the described server and leave it empty for the undescribed server
- **AND** compiling both servers to native harness MCP outputs MUST remain valid and byte-identical for the undescribed server without leaking unsupported keys into strict native schemas

### Requirement: Rules compile to Devin CLI rule files at repository scope

Harness Compilation SHALL compile a rule for the Devin CLI harness target at repository scope to `rules/<name>.md`: YAML frontmatter followed by the rule body unchanged. The frontmatter SHALL declare the rule's activation in `trigger`. The value SHALL be `always_on` when the rule always applies, otherwise `glob` when the rule has globs, otherwise `model_decision` when the rule has a description, otherwise `manual`. A `glob` rule SHALL carry its globs as the `globs` list, and a rule that always applies MUST NOT carry `globs`. A description SHALL be emitted as `description` whenever the rule has one. Extension fields preserved on the rule MUST NOT be emitted or change the activation. At machine scope the Devin CLI harness target MUST emit no rule artifact and MUST report the warning `rule.devin.unsupported`, because Devin CLI reads user rules from `~/.devin/rules`, outside the machine root this harness target writes.

#### Scenario: A rule without metadata is a manual Devin rule

- **WHEN** a rule with no description, no globs and `alwaysApply` unset is compiled for Devin CLI at repository scope, with and without an extension field named `trigger`
- **THEN** the only artifact MUST be `rules/<name>.md` holding `trigger: manual` frontmatter followed by the body, with no diagnostic

#### Scenario: An always-applied rule is always on in Devin

- **WHEN** a rule with `alwaysApply: true` and globs is compiled for Devin CLI at repository scope
- **THEN** the artifact frontmatter MUST declare `trigger: always_on` and MUST NOT carry `globs`

#### Scenario: A glob-scoped rule keeps its globs in Devin

- **WHEN** a rule with globs and a description, and `alwaysApply` unset, is compiled for Devin CLI at repository scope
- **THEN** the artifact frontmatter MUST declare `trigger: glob`, the description, and every glob as one `globs` list entry

#### Scenario: A described rule is applied by model decision in Devin

- **WHEN** a rule with a description, no globs and `alwaysApply` unset is compiled for Devin CLI at repository scope
- **THEN** the artifact frontmatter MUST declare `trigger: model_decision` and a `description` that reads back as the source description, including YAML-significant characters

#### Scenario: A Devin rule at machine scope is not emitted

- **WHEN** a rule is compiled for Devin CLI at machine scope
- **THEN** no artifact MUST be emitted and the only diagnostic MUST be the warning `rule.devin.unsupported` naming the rule

### Requirement: Rules compile to Claude Code rule files

Harness Compilation SHALL compile a rule for the Claude Code harness target to `rules/<name>.md` at repository and machine scope. A rule that has globs and does not always apply SHALL carry the globs as the `paths` list in YAML frontmatter, followed by the rule body unchanged. Every other rule SHALL be emitted as its body alone, without frontmatter, which Claude Code loads in every session. A rule description has no Claude Code representation: it MUST be omitted and reported with the warning `rule.claude.metadata-dropped`. Extension fields preserved on the rule MUST NOT be emitted. Claude Code reads a `---`-delimited block on the first lines of a rule file as frontmatter, so a body emitted alone that opens with such a block can scope or hide the rule: the body MUST still be emitted unchanged, and the warning `rule.claude.body-frontmatter` MUST be reported.

#### Scenario: A glob-scoped rule is path-scoped in Claude Code

- **WHEN** a rule with globs and `alwaysApply` unset is compiled for Claude Code
- **THEN** the only artifact MUST be `rules/<name>.md` holding a `paths` list with every glob as one entry, followed by the body, with no diagnostic

#### Scenario: A rule without path scope is emitted as its body for Claude Code

- **WHEN** a rule with no metadata, a rule with `alwaysApply: true` and globs, and a rule whose only metadata is an extension field named `paths` are compiled for Claude Code
- **THEN** each artifact MUST be exactly the rule body, with no diagnostic

#### Scenario: A rule description is dropped for Claude Code with a warning

- **WHEN** a rule with a description is compiled for Claude Code
- **THEN** the artifact MUST NOT contain the description and the only diagnostic MUST be the warning `rule.claude.metadata-dropped` naming the rule

#### Scenario: A leading frontmatter block in a Claude Code rule body is reported

- **WHEN** a rule without metadata whose body opens with a `---` line, a `paths` entry and a closing `---` line is compiled for Claude Code, alongside a body that opens with a lone `---` line and the same block behind emitted `paths` frontmatter
- **THEN** the first artifact MUST be exactly the rule body and its only diagnostic MUST be the warning `rule.claude.body-frontmatter` naming the rule, and the other two rules MUST compile with no diagnostic

### Requirement: Rule globs written as one string split at top-level commas

Rule ingestion SHALL read a `globs` value written as one string as a comma-separated list of patterns, splitting only at commas outside braces, so a brace alternation such as `*.{ts,tsx}` stays one pattern. Whitespace around every comma SHALL be removed and empty entries dropped, so joining the patterns with commas gives the same text as before. Every brace counts, escaped or not. A string whose braces do not balance, or close before they open, MUST be split at every comma. A `globs` value written as a list MUST keep each entry as one pattern.

#### Scenario: A brace glob keeps its commas

- **WHEN** a rule declares `globs` as the string `src/**/*.{ts,tsx}, docs/**/*.md`, as a string with nested braces, as a string with whitespace around a comma inside braces, as strings whose braces are unclosed or close before they open, and as a list holding an entry with a comma
- **THEN** the first rule MUST have exactly the globs `src/**/*.{ts,tsx}` and `docs/**/*.md`, nested braces MUST stay inside one pattern, the whitespace MUST be removed, each unbalanced string MUST be split at every comma, each list entry MUST stay one pattern unchanged, and the comma-joined patterns of every string MUST equal the comma-joined result of splitting it at every comma

### Requirement: Sync installs rules for Devin CLI and Claude Code

`sync` SHALL install each rule of a source selected with `all: true` for the Devin CLI and Claude Code harness targets at the paths their compiled artifacts name: `.devin/rules/<name>.md` and `.claude/rules/<name>.md` at repository scope, and `rules/<name>.md` under the Claude Code machine root at machine scope. An installed rule MUST be removed when it is no longer selected, and a rule file `sync` did not install MUST be kept.

#### Scenario: Repository sync installs rules for Devin CLI and Claude Code

- **WHEN** a source that contains rules, one of them scoped by a brace glob, is selected with `all: true` in the repository configuration, the harness targets are Devin CLI and Claude Code, and `sync` runs
- **THEN** `.devin/rules/<name>.md` MUST hold each rule with its `trigger` frontmatter, `.claude/rules/<name>.md` MUST hold each rule with its `paths` frontmatter or body alone, the brace glob MUST be one `globs` entry and one `paths` entry, and `sync --check` MUST report no drift

#### Scenario: Unselected rules are removed and handwritten rules are kept

- **WHEN** rules were installed for Devin CLI and Claude Code at repository scope, a handwritten rule file exists beside them, the selection is removed, and `sync` runs
- **THEN** every installed rule file MUST be gone and each handwritten rule file MUST be unchanged

#### Scenario: Machine sync installs rules for Claude Code only

- **WHEN** a source that contains a rule is selected with `all: true` in the user configuration, the harness targets are Devin CLI and Claude Code, and `sync` runs
- **THEN** the rule MUST be installed under `rules/` in the Claude Code machine root, no rule file MUST be written under the Devin CLI machine root, and `sync` MUST succeed while reporting `rule.devin.unsupported`

