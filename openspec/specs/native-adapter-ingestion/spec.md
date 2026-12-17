# native-adapter-ingestion Specification

## Purpose
Discover native resources from explicitly selected source layouts without requiring authors to publish duplicate curated packages.

## Requirements

### Requirement: Adapter source rules are explicit and bounded

An adapter MAY declare `ingest` rules per kind. Rules SHALL describe relative source markers, resource identity and file mappings as data, with optional metadata, dependencies, exclusions and aggregate fragments. Discovery MUST NOT execute repository or adapter commands, modify the source, or authorize additional destinations. Existing adapters without rules and curated packages MUST remain usable without native opt-in.

#### Scenario: Independent adapter declares a native layout

- **WHEN** a user selects a non-built-in adapter with valid rules for a native directory
- **THEN** matching files produce the declared resource without a curated copy, source edits or installer execution

#### Scenario: Invalid source declarations fail closed

- **WHEN** a declaration contains an unknown field, executable directive, absolute path or escaping traversal
- **THEN** validation refuses it with a diagnostic identifying the offending field before using the rule

#### Scenario: Existing curated selection is unchanged

- **WHEN** a source without native opt-in provides an existing curated package alongside native files
- **THEN** the curated selection retains its identity and mapping and no native resources are inferred

### Requirement: Native Herdr discovery preserves package boundaries

The Herdr App adapter SHALL recognize standalone mods, native mod directories and owner-grouped plugin collections. Each mod MUST have a stable identity and exact file bytes. Declared helpers, display metadata and shortcuts MUST retain their intended ownership. Source rules MUST NOT bypass existing package limits, shipped-name restrictions, fragment checks or destination policy.

#### Scenario: Plugin collection contains multiple mods

- **WHEN** a plugin contains a main mod, a helper, a declared dependency, a shortcut for the main mod and display files
- **THEN** each mod is discoverable once, the main mod retains its dependency and shortcut, and display files are not installed

#### Scenario: Standalone and native directory sources agree

- **WHEN** the same named mod is provided standalone with stable identity and under a native mods directory with equivalent mappings
- **THEN** both sources yield the same resource name, payload and delivery mapping independent of the temporary checkout path

#### Scenario: Unsafe or incomplete package is refused

- **WHEN** a match includes a symlink escape, unsupported helper destination, missing required file, invalid aggregate, shipped name or exceeded limit
- **THEN** a path-specific diagnostic identifies the problem and no incomplete package is installed or published

#### Scenario: Competing matches are ambiguous

- **WHEN** distinct source paths claim the same resource coordinate or conflicting file or shortcut ownership
- **THEN** the conflict is reported without silently choosing a winner or partially applying the conflicting result

### Requirement: Direct and hosted discovery preserve evidence

Native selections SHALL use the same validated content and delivery mappings across exact Git snapshots, directory sources and mirrored Marketplace registries. Existing source evidence, trust, assessment, acquisition lock and ownership requirements MUST still apply.

#### Scenario: Identical source through three channels

- **WHEN** equivalent native inputs and the same adapter revision are resolved through all three source types
- **THEN** the name, content and mapping digests, dependencies and fragments agree while each source retains its actual origin and relative path

#### Scenario: New adapter revision needs fresh approval

- **WHEN** ingestion rules change the selected adapter digest after a user trusted its previous revision
- **THEN** the old approval cannot authorize new writes and refusal leaves existing files and ownership state intact
