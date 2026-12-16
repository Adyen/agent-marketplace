## Why

Curated host packages for application targets such as Herdr App need to contribute keyed entries into shared host configuration files (`keys.json` and `programs.json`) alongside or without placed files. Today, place delivery can only write whole owned files and leaves `keys.json` as manual advice, so mods cannot deliver their default shortcuts, icon packs cannot register entries in `programs.json`, and fragment-only shortcut packs cannot be packaged at all.

Shared host files also differ from compiled agent-harness aggregates in one critical way: users frequently customize key bindings or move `keys.json` aside using the host app's reset hatch. Silently restoring edited bindings on the next `sync` would destroy user customization, while inferring ownership from equal bytes would risk adopting or pruning unmanaged user entries.

## What Changes

- Extend target-profile declarations (`agent-marketplace.io/target-profile/v1`) with an `aggregates:` map specifying each shared file's target-root-relative path, format (`json`), fragment filename, allowed container patterns (exact names or `prefix:*` wildcards), and `on_edit` policy (`cede` or `restore`), plus per-kind aggregate bindings.
- Extend target-import manifests (`agent-marketplace.io/target-import/v1`) with explicit `fragments:` mappings and allow fragment-only packages (such as shortcut packs) whose kinds bind aggregates without requiring placed payload files.
- Extend the existing durable ownership store (`internal/ownership`) with a generic `profile-entry` kind keyed by `(aggregate_file, container, key)`, bound to the canonical installation root and package/profile identity—reusing the existing safety backups and journaled `dependencytxn` publication without introducing a second ownership store.
- Define explicit `on_edit: cede` and `on_edit: restore` lifecycle semantics, including durable ceded tombstones for edited, deleted, or file-reset `cede` entries, whole-set cross-package and unmanaged-key conflict refusal before mutation, and selective retirement on deselection/removal.
- Extend the built-in `herdr-app` profile with `keys` (`keys.json`, `on_edit: cede`, containers `global`, `terminal`, `layout:*`, `mod:*`) and `programs` (`programs.json`, `on_edit: restore`, container `programs`) aggregates, add `herdr-app/icons` and fragment-only `herdr-app/shortcuts` kinds, allow optional `keys` fragments on `mod` and `layout`, keep unkeyed `programs.json` lists (`shells`, `interpreters`) strictly unmanaged, and emit a one-time diagnostic warning on the first `keys.json` mutation.

## Capabilities

### New Capabilities
- `target-profile-aggregates`: Profile-declared generic owned-entry aggregates for place targets—container allowlists, fragment-only packages, `on_edit: cede|restore` lifecycle, ceded tombstones and re-add rules, whole-set conflict refusal, selective retirement, and journaled crash recovery.

### Modified Capabilities
- `herdr-app-target`: Add `keys.json` and `programs.json` aggregates, `herdr-app/icons` and fragment-only `herdr-app/shortcuts` kinds, unkeyed list preservation, and the one-time `keys.json` host-behavior warning.
- `owned-entry-reconciliation`: Add generic `profile-entry` identity, profile-declared container allowlists, `on_edit: cede` drift/deletion handling, and ceded-entry tombstones in the single durable ownership store.
- `materialization`: Enforce whole-set aggregate conflict refusal across selected place packages before mutating placed files or aggregate files.
- `resource-removal`: Retire only unchanged proven-owned aggregate entries on deselection or removal, preserve edited and unmanaged entries, and clear package cede tombstones on package removal.
- `backup-recovery`: Cover target-profile aggregate mutations with mandatory safety backups and journaled crash recovery where read-only commands refuse pending journals without replay.

## Impact

- Affected packages: `internal/targetprofile`, `internal/ownership`, `internal/materialize`, `internal/dependencytxn`, `internal/lifecycle`, `pkg/marketplace/ingest`, and `e2e`.
- Consumer configuration stays `apiVersion: agent-marketplace/v4`; no consumer config migration is required.
- Out of scope: register delivery mode, Windows support, whole-file replacement of shared host files, a parallel ownership database, or ownership inference from byte equality.

## Release note

Herdr App packages can now add shortcuts and program icon entries without taking ownership of the whole configuration file. Sync keeps your edits to managed shortcuts and restores managed program entries; unmanaged entries stay untouched. If you already approved the built-in Herdr App profile, approve its new revision before syncing.
