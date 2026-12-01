## 1. Profile and import schema

- [x] 1.1 Extend `internal/targetprofile` `Profile` and `Kind` structs and strict YAML validation with `aggregates:` (`file`, `format: json`, `fragment`, `containers` allowlist, `on_edit: cede|restore`) and per-kind `aggregates:` references, rejecting escaping paths, unknown formats, empty container lists, and invalid `on_edit` values.
- [x] 1.2 Extend `internal/targetprofile` import manifests (`agent-marketplace.io/target-import/v1`) with `fragments:` declarations, allowing fragment-only packages for aggregate-bound kinds, validating fragment JSON against the declared container allowlist, and refusing unkeyed or disallowed containers (such as `programs.json`'s `shells` and `interpreters`).
- [x] 1.3 Update the built-in `herdr-app` profile in `internal/targetprofile/builtin.go` with `keys` (`keys.json`, `on_edit: cede`) and `programs` (`programs.json`, `on_edit: restore`) aggregates, `icons` and fragment-only `shortcuts` kinds, and optional `keys` fragments on `mod` and `layout`.

## 2. Ownership state and reconciliation

- [x] 2.1 Add `KindProfileEntry` (`profile-entry`) and ceded-tombstone records `(package_id, file, container, key)` plus per-root one-time warning tracking to `internal/ownership` within the existing single durable `Record` schema, preserving non-secret digest-only invariants.
- [x] 2.2 Implement `on_edit: cede` and `on_edit: restore` classification in `internal/ownership`: restore drifted/deleted `restore` entries, cede edited/deleted/file-reset `cede` entries into tombstones without overwriting or re-adding, never infer ownership from equal bytes, and clear package tombstones on package removal.
- [x] 2.3 Reuse existing safety backups, advisory file locking, and `dependencytxn` journaled publication/recovery for target-profile aggregate mutations, ensuring read-only commands return `dependency.recovery-required` without replay.

## 3. Whole-set planning, materialization, and retirement

- [x] 3.1 Implement whole-set aggregate preflight in `internal/materialize`: detect cross-package key conflicts (refusing both packages deterministically regardless of iteration order) and unmanaged same-key collisions (refusing the colliding package as a unit without adoption) before mutating placed files or aggregate files.
- [x] 3.2 Wire format-preserving JSON aggregate patching, selective retirement (pruning only unchanged proven-owned entries and preserving edited/unmanaged entries and unkeyed lists), and the one-time Herdr `keys.json` host-behavior warning into `internal/materialize` and `internal/lifecycle`.

## 4. Verification and gates

- [x] 4.1 Add annotated unit and recovery tests:
  - `internal/materialize/target_profile_aggregate_test.go`: `TestAggregatePreservesUnownedSameKey`, `TestAggregateEditCedeAndReadd`, `TestUnkeyedProgramListRemainsUnmanaged`.
  - `internal/ownership/target_profile_aggregate_recovery_test.go`: `TestAggregateOwnershipRecoveryAndSelectiveRetirement`.
- [x] 4.2 Add annotated end-to-end public gate test `e2e/target_profile_aggregates_test.go`: `TestTargetProfileAggregatePublicGate` covering Herdr `keys.json`, `programs.json`, `icons`, fragment-only `shortcuts`, unmanaged collision, edit/cede/re-add, and crash recovery.
- [x] 4.3 Run focused witness checks, `make spec-check`, `make validate`, and applicable E2E gates, then archive `target-profile-aggregates` in the final implementation commit targeting `feat/target-profiles`.
