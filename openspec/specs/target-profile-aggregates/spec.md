# target-profile-aggregates Specification

## Purpose
Defines how target profiles declare shared aggregate files (such as `keys.json` and `programs.json`) and how owned fragment entries are materialized, reconciled under explicit `on_edit` policies, and selectively retired within the single durable ownership store.

## Requirements

### Requirement: Target profiles bound declared aggregate files and containers

A target profile SHALL declare shared aggregate files explicitly under `aggregates:`, specifying a target-root-relative `file`, `format: json`, `fragment` name, a non-empty `containers` allowlist (exact names or `prefix:*` wildcards), and an explicit `on_edit` policy (`cede` or `restore`). Each kind MAY reference declared aggregates, and a kind with declared aggregates and no `into:` directories MAY package fragments without placed payload files.

#### Scenario: Fragment outside declared containers refuses at validation
- **WHEN** a package fragment contains a top-level container not admitted by the profile's `containers` allowlist, or targets an unkeyed list such as `shells` or `interpreters`
- **THEN** import validation and `target dry-run` MUST refuse the package with an explicit diagnostic and write no target files

#### Scenario: Fragment-only package imports and materializes without placed files
- **WHEN** a package of a fragment-only kind supplies a valid aggregate fragment with no placed file mappings
- **THEN** import validation MUST accept the package and `sync` MUST merge its owned entries into the declared aggregate file without requiring any placed payload file

### Requirement: Target-profile aggregate entries share the single durable ownership store

Owned aggregate entries for target profiles SHALL use the `profile-entry` kind keyed by `(aggregate_file, container, key)` in the existing canonical-root durable ownership store (`$XDG_STATE_HOME/agent-marketplace`), bound to the owning package and profile digest. Ownership MUST NEVER be inferred from equal bytes on disk or stored in a parallel ownership database.

#### Scenario: Unowned same-key entry survives even when bytes match
- **WHEN** a shared aggregate file already contains an unmanaged entry at `(container, key)` whose value matches or differs from a selected package's fragment entry
- **THEN** `sync` MUST preserve the existing entry byte-for-byte, refuse the colliding package without adopting the entry, and record no ownership for that key

#### Scenario: Missing or corrupt ownership state fails closed for profile aggregates
- **WHEN** the durable ownership state for a canonical target root is missing or unreadable while an aggregate file exists on disk
- **THEN** `sync` MUST treat every existing entry in the aggregate file as unmanaged, prune nothing, and refuse colliding desired entries

### Requirement: Profile aggregate edits follow explicit cede or restore policy

When a proven-owned profile aggregate entry drifts or disappears on disk, `sync` SHALL apply the declared `on_edit` policy. Under `restore`, `sync` MUST restore the package's desired value. Under `cede`, `sync` MUST preserve any edited bytes, drop active ownership, record a durable ceded tombstone for `(package_id, aggregate_file, container, key)`, and neither overwrite nor re-add the entry on later syncs.

#### Scenario: Edited or deleted cede entry is preserved and not re-added on later sync
- **WHEN** a user edits an owned entry, deletes an owned entry, or moves aside an aggregate file declared with `on_edit: cede`, and then runs `sync` again
- **THEN** `sync` MUST keep any edited bytes unchanged, record a ceded tombstone, report the entry as ceded, and neither overwrite nor re-add the entry on subsequent syncs or package upgrades

#### Scenario: Re-adding a ceded entry requires package removal and reinstall
- **WHEN** a user removes a package that has a ceded entry tombstone and later reinstalls that package
- **THEN** package removal MUST clear the package's ceded tombstones
- **AND** reinstalling MUST place the entry only if the key is absent on disk, or refuse as an unmanaged collision if a user value still occupies that key

#### Scenario: Drifted or deleted restore entry is restored on sync
- **WHEN** a user edits or deletes a proven-owned entry in an aggregate file declared with `on_edit: restore`
- **THEN** the next mutating `sync` MUST restore the package's desired value while preserving unrelated unmanaged entries and unkeyed lists

### Requirement: Whole-set aggregate conflicts refuse deterministically before mutation

Before writing any placed file or aggregate file for a target root, materialization SHALL validate all selected packages targeting that root as one set. Conflicting claims on the same `(aggregate_file, container, key)` across two selected packages MUST refuse both packages deterministically regardless of package order, leaving existing files and ownership state unchanged.

#### Scenario: Cross-package key conflict refuses both packages independent of order
- **WHEN** two selected packages both declare entries for the same `(aggregate_file, container, key)`
- **THEN** `sync` MUST refuse both packages before mutating any placed file or aggregate file, regardless of package iteration order, while independent non-colliding packages remain unaffected

### Requirement: Aggregate retirement removes only unchanged proven-owned entries

Deselecting or retiring a package SHALL prune only aggregate entries proven owned by that package whose current on-disk value still matches its recorded digest. Edited owned entries (under either `cede` or `restore`), unmanaged entries, and unkeyed lists MUST remain byte-for-byte untouched.

#### Scenario: Deselection prunes unchanged owned entries and preserves edited and unowned values
- **WHEN** a package owning two aggregate entries is deselected after the user edited one entry and left an unmanaged sibling entry in the same file
- **THEN** `sync` MUST remove only the unchanged proven-owned entry, preserve the edited entry and the unmanaged sibling byte-for-byte, and report the edited entry as ceded
