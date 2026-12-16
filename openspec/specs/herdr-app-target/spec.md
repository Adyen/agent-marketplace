# herdr-app-target Specification

## Purpose
Defines the curated built-in `herdr-app` target profile for macOS and Linux: how `herdr-app/mod`, `herdr-app/layout`, and `herdr-app/theme` packages place through the generic place engine, how incomplete or colliding packages refuse during curation, and how local CLI and TUI status separates placement, manual setup, prerequisites, verification, and runtime evidence without claiming readiness.

## Requirements

### Requirement: Built-in Herdr app profile uses the place engine on macOS and Linux
The CLI and Marketplace SHALL provide the curated `herdr-app` target profile for macOS and Linux supporting `herdr-app/mod`, `herdr-app/layout`, and `herdr-app/theme` packages through the existing exact-profile place engine, approval receipts, ownership state, and recovery rules.

#### Scenario: Curated Herdr source shapes place through the generic engine
- **WHEN** a user approves and enables `herdr-app` on macOS or Linux and syncs curated `herdr-app/mod`, `herdr-app/layout`, and `herdr-app/theme` packages with explicit payload and permitted support-file mappings
- **THEN** Agent Marketplace places each mapped file under the approved `herdr-app` root without invoking any upstream installer or rewriting payload bytes
- **AND** existing unmanaged files outside mapped destinations remain unchanged

#### Scenario: Shipped Herdr names and undeclared destinations refuse before placement
- **WHEN** `target dry-run` or Marketplace ingestion validates a `herdr-app` package whose name matches a profile `host.shipped` entry or whose mapping targets a path outside declared `into` or `support_files`
- **THEN** validation refuses with an explicit diagnostic and places no files

#### Scenario: Unowned Herdr destination collision refuses without adoption
- **WHEN** a curated `herdr-app` package targets a path already occupied by an unmanaged file under the `herdr-app` root
- **THEN** placement refuses the colliding package, names the occupied destination and its unowned classification, and leaves the existing file untouched without adopting it

### Requirement: Incomplete Herdr packages require curation repair
Known incomplete Herdr packages—including mods that depend on unbundled external helpers and layouts containing unresolved placeholders or missing scripts—SHALL be refused as curation failures rather than accepted because placement or an initial-load check succeeded.

#### Scenario: Unbundled helper dependency refuses until bundled in payload
- **WHEN** an author validates a `herdr-app/mod` manifest that attempts to pull a helper outside the selected source root or leaves a required package-owned helper unbundled
- **THEN** curation refuses the incomplete source and does not substitute paths or load a checkout sibling
- **AND** once the author bundles the helper at a supported native path inside the mod payload, validation succeeds

#### Scenario: Unresolved layout placeholders and missing scripts are not repaired by the engine
- **WHEN** a `herdr-app/layout` source contains unresolved template placeholders or relies on an unbundled external script
- **THEN** curation refuses the incomplete package as a distinct failure from helper bundling
- **AND** Agent Marketplace performs no template substitution, installer execution, or host replacement

### Requirement: Herdr package status separates placement, setup, prerequisites, verification, and runtime evidence
Local CLI and TUI views for `herdr-app` packages SHALL present profile revision, package revision, host version status, named check scope and result, manual setup, unmet prerequisites, and runtime evidence as distinct facts without inferring functional readiness.

#### Scenario: Theme without a host check reports not-configured and unverified
- **WHEN** a `herdr-app/theme` package is placed under `herdr-app`
- **THEN** local status reports its verification state as `not-configured` and unverified
- **AND** running `target verify` on that theme refuses with `target.place.check-unavailable`

#### Scenario: Passing initial-load check never claims runtime readiness or completed manual setup
- **WHEN** a `herdr-app/mod` package with pending `manual_setup` passes the `initial-load` host check
- **THEN** local status reports placement, the `initial-load` check scope/result, host version status, and pending `manual_setup` separately
- **AND** runtime evidence remains not exercised unless an explicit named runtime scenario was actually exercised

### Requirement: Built-in Herdr app profile delivers owned entries into keys.json and programs.json

The built-in `herdr-app` profile SHALL declare `keys` (`keys.json`, `on_edit: cede`, containers `global`, `terminal`, `layout:*`, `mod:*`) and `programs` (`programs.json`, `on_edit: restore`, container `programs`) JSON aggregates, add `herdr-app/icons` and fragment-only `herdr-app/shortcuts` kinds, and permit optional `keys` fragments on `mod` and `layout`. Unkeyed lists (`shells`, `interpreters`) MUST remain unmanaged.

#### Scenario: Herdr icons and shortcuts merge without disturbing unkeyed program lists
- **WHEN** a user syncs a `herdr-app/icons` package with a `programs.json` fragment and a fragment-only `herdr-app/shortcuts` package with a `keys.json` fragment alongside existing `shells` and `interpreters` lists in `programs.json`
- **THEN** Agent Marketplace MUST place icon files under `icons/`, merge owned `programs` and `keys` entries into `programs.json` and `keys.json`, and leave `shells`, `interpreters`, and unrelated unmanaged entries untouched

#### Scenario: First Herdr keys.json mutation emits a one-time host-behavior warning
- **WHEN** Agent Marketplace creates or mutates `keys.json` under an approved `herdr-app` root for the first time
- **THEN** `sync` MUST emit a one-time diagnostic warning explaining that Herdr App treats a modified `keys.json` as user-owned for future default shortcuts
- **AND** subsequent syncs against the same root MUST NOT repeat that warning
