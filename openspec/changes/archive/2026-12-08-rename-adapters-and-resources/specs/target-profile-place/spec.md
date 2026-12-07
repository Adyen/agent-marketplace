## MODIFIED Requirements

### Requirement: Target enable and disable change only the target ID

`adapter enable <id>` SHALL add only the adapter ID, and only for a selected, known adapter that organization policy admits. `adapter disable <id>` SHALL remove only the adapter ID. Both commands MUST keep the adapter selection and MUST NOT retire an installation. When the user root has no authored target list, they MUST write `harnesses:`.

#### Scenario: Enable requires a selected, admitted profile

- **WHEN** `adapter enable <id>` names an adapter that is not selected, is unknown, or is blocked by organization policy
- **THEN** the command MUST refuse and leave configuration unchanged

#### Scenario: Disable preserves the profile selection and installation

- **WHEN** `adapter disable <id>` runs for an enabled adapter with an installed resource
- **THEN** only the adapter ID MUST be removed from the list, the selection MUST remain, and the installed files and their ownership records MUST remain

### Requirement: Approval receipts bind the exact host context

An interactive trust receipt recorded by `agent-marketplace adapter trust <id> [--enable] [--json]` SHALL record:

- the exact OS, adapter ID and adapter digest;
- the canonical target root and the canonical state store;
- the declared command roles;
- when commands exist, the canonical absolute executable and its digest.

Before prompting for confirmation, `adapter trust` MUST present a human-readable summary naming the adapter, source, canonical target directory, permitted write destinations/aggregates, permitted host commands and executable digest (or no-execution), and selected resource count. When `--enable` is passed, confirming trust MUST also enable the adapter in user configuration. When the adapter declares no commands, the receipt MUST record that no execution is authorized. Executable bindings MUST be rechecked immediately before execution.

#### Scenario: A changed executable invalidates its approval

- **WHEN** the executable digest no longer matches its trust receipt
- **THEN** execution MUST refuse naming the mismatch and run no host command

#### Scenario: Adapter trust prints human-readable summary and supports enable

- **WHEN** a user runs `agent-marketplace adapter trust <id> --enable` in a terminal and types `yes`
- **THEN** the prompt MUST display the adapter label, canonical target directory, permitted write paths, host commands (or no-execution), and selected resource count in human-readable form
- **AND** after confirmation it MUST record the trust receipt, enable `<id>` in user configuration, and print the next command

### Requirement: Organization preapproval is exact

Organization `adapter_pretrusts` SHALL match an exact canonical target root and an exact canonical state root under admitted platform bases. Wildcards, prefixes and raw environment values MUST NOT grant trust.

#### Scenario: A mismatched state root produces no receipt

- **WHEN** organization `adapter_pretrusts` names a different canonical state root
- **THEN** no receipt MUST be produced or used, and placement MUST refuse naming the mismatch

### Requirement: Retirement is explicit and bound to a recorded installation

Retiring an installation via `agent-marketplace adapter retire <adapter-id-or-installation-id>` SHALL require a stable installation ID (explicitly provided, or uniquely inferred from `<adapter-id>` when the current state root holds exactly one recorded installation for that adapter), the recorded root and state, and interactive confirmation. Non-TTY use and `--yes` MUST refuse. Retirement MUST remove only unchanged owned files and MUST keep edited and unowned bytes.

#### Scenario: Retirement keeps edited and unowned files

- **WHEN** a user retires an installation in which one owned file was edited and an unowned file sits beside the resource files
- **THEN** unchanged owned files MUST be removed, the edited file and the unowned file MUST remain byte-for-byte, and the edited file MUST be reported as ceded

#### Scenario: Non-interactive retirement refuses

- **WHEN** retirement runs without a TTY or with `--yes`
- **THEN** it MUST refuse and change no file or record

#### Scenario: Adapter retire accepts unambiguous adapter ID

- **WHEN** a user runs `agent-marketplace adapter retire <adapter-id>` in a terminal when exactly one installation is recorded for `<adapter-id>`
- **THEN** the command MUST resolve that installation, preview the removable and ceded files, and retire it upon typing `yes`

### Requirement: Target verify runs only the named approved check

`resource verify <locator> [--installation <installation-id>]` SHALL run only the named trusted check and, when declared and trusted by the adapter, its `version_probe`, and record exact revisions, host-version status, the result and its evidence source, without installing, activating or repairing anything. When `--installation` is omitted, the CLI MUST infer the installation ID for the adapter's current trusted root. When resource files have drifted, it MUST report the drift and refuse without running a check or writing anything.

#### Scenario: Target verify refuses drifted files without running checks

- **WHEN** `resource verify` runs for an installation whose files include an edit
- **THEN** it MUST report the edited path as drift and refuse, run no host command, and write no result, config, lock, trust, ownership or target file

#### Scenario: Target verify runs only the named check

- **WHEN** `resource verify <locator> --installation <id>` runs for an unchanged installation whose adapter declares no `version_probe`
- **THEN** it MUST run only that trusted check, record its exact revisions, `unknown` host-version status, result and evidence source, and install, activate or repair nothing

#### Scenario: Resource verify infers active installation ID

- **WHEN** `resource verify <locator>` runs without `--installation` for an unchanged installation under the current trusted root
- **THEN** it MUST infer the active installation ID for that adapter, run only the named trusted check, and record the verification result

### Requirement: Explicit target verify probes approved host version consistently
When an adapter declares a trusted `version_probe`, `resource verify` SHALL probe and record the host version and verified-range status consistently with `sync` alongside the named verification check result.

#### Scenario: Target verify records probed host version status
- **WHEN** a user runs `resource verify <adapter-id>.<local-kind>/<name>` (with or without `--installation <id>`) for an adapter with a trusted `version_probe`
- **THEN** the command runs the trusted version probe and named check and records the detected host version and verified-range status in both output and ownership state

### Requirement: Human-facing scoped kind locators use dot syntax without percent-encoding

Human-facing configuration locators and CLI arguments SHALL represent an adapter-scoped kind as `<adapter-id>.<local-kind>` (for example `tools/herdr-app.mod/night-light` and `herdr-app.mod/night-light`) rather than URL-encoded `%2F`. Any percent-encoding required for HTTP URL paths MUST remain strictly inside the HTTP transport layer. Unscoped built-in resource kinds MUST remain unchanged.

#### Scenario: Consumer config and CLI accept dot-separated scoped kinds without percent-encoding

- **WHEN** a user selects `tools/herdr-app.mod/night-light` in v4 configuration and runs `agent-marketplace resource verify herdr-app.mod/night-light`
- **THEN** the CLI MUST parse the scoped kind as adapter `herdr-app` and local kind `mod` without requiring `%2F`, and encode any HTTP transport path internally

#### Scenario: Malformed or percent-encoded human-facing scoped kind refuses clearly

- **WHEN** a user supplies a malformed scoped kind token or literal `%2F` in a human-facing locator or CLI argument
- **THEN** the command MUST refuse with a diagnostic naming the expected `<adapter-id>.<local-kind>` format

### Requirement: Target-profile packages and profiles work from Git and local-directory sources

Consumers SHALL be able to select, trust, enable, sync, verify, and retire adapter-scoped resources from Git registries and local-directory sources in v4 configuration, using built-in, Git, or local adapters (`adapters/<id>.yaml`, `resources/<id>/<kind>/<name>/`) without requiring a hosted Marketplace. Git sources MUST pin exact commits in acquisition locks, and all place safety invariants (interactive trust, containment, unowned collision refusal, and durable ownership state) MUST apply.

#### Scenario: Local-directory target package deploys with built-in profile after approval

- **WHEN** a user configures a local-directory source containing a curated `herdr-app.mod/night-light` resource, trusts `herdr-app`, enables `herdr-app`, and runs `agent-marketplace sync`
- **THEN** `sync` MUST place the resource files into the trusted `herdr-app` root and commit ownership records without requiring a hosted Marketplace

#### Scenario: Git registry target package pins in acquisition lock and deploys after approval

- **WHEN** a user configures a Git registry source containing a curated `herdr-app.mod/night-light` resource, trusts and enables `herdr-app`, and runs `agent-marketplace sync`
- **THEN** `sync` MUST pin the Git commit in the layer's v2 acquisition lock and place the resource files into the trusted root with full ownership tracking

#### Scenario: Unapproved or colliding Git and local target packages still fail closed

- **WHEN** a Git or local adapter-scoped resource targets an untrusted root or collides with an unowned file
- **THEN** `sync` MUST skip the untrusted adapter or refuse the collision without overwriting unowned bytes or bypassing trust
