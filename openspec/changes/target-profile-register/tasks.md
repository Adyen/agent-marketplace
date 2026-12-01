## 1. Profile Schema, Approval Roles, and ID Validation

- [x] 1.1 Extend `internal/targetprofile` to parse and validate `deliver: register` kinds (`identity`, `register`, `unregister`, `inventory`), rejecting shell interpolation or inline `{id}`/`{path}` concatenation in argv elements.
- [x] 1.2 Enforce strict registration ID validation (`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`) before staging, journaling, or invoking host commands.
- [x] 1.3 Extend `targetprofile.ApprovalBinding` and approval verification to bind `inventory`, `register`, and `unregister` command roles to the canonical host executable path and SHA-256 digest, re-verifying before every invocation.

## 2. Shared Immutable Register Generations and Garbage Collection

- [x] 2.1 Add `PlanRegister` and `PublishRegisterUnderPackagesLock` in `internal/packagegen` using the shared `packages/<64-hex>` store with domain-separated key `agent-marketplace/register-generation/v1`.
- [x] 2.2 Extend `packagegen.GarbageCollect` to retain generations referenced by committed register ownership records and pending register journals (previous and desired keys), preserving generations referenced by other installations.

## 3. Durable Register Ownership and Exact-State Transaction Journal

- [x] 3.1 Extend `internal/ownership` single-store records with durable register installation entries keyed by installation ID, registration ID, profile identity, and canonical generation path (never inferring ownership from path-under-store alone).
- [x] 3.2 Add register transaction intents and crash recovery in `internal/dependencytxn` recording previous/desired canonical paths, generation keys, profile revision, and approved executable digest, ensuring read-only commands return `dependency.recovery-required` without replay and unexpected live inventory paths halt pending with `target.register.unexpected-inventory-path`.

## 4. Register Delivery, Deselection, and Explicit Retirement Wiring

- [x] 4.1 Implement live inventory querying, ownership classification, host-owned enable/disable preservation, install/upgrade/deselection register transitions, and per-target advisory serialization in the sync pipeline.
- [x] 4.2 Extend `agent-marketplace target retire <installation-id>` to support interactive retirement of recorded register installations with live inventory match and approved executable verification, refusing missing/changed executables or non-interactive/`--yes` calls.

## 5. Annotated Tests, Gates, and Archive

- [x] 5.1 Add unit and crash-recovery tests with `// spec:` annotations covering all new and modified scenarios, including `TestRegisterGenerationRetainedByInventoryReferences`, `TestRegisterNeverAdoptsStorePathAlone`, `TestRegisterPreviousDesiredStateRecovery`, `TestReadOnlyRegisterRecoveryDoesNotReplay`, `TestUnexpectedInventoryPathStaysPending`, `TestRegisterRejectsOptionLikeIdentity`, and `TestRetireRequiresRecordedInstallation`.
- [x] 5.2 Add end-to-end public gate witness `TestTargetProfileRegisterPublicGate` in `e2e/target_profile_register_test.go` covering install, upgrade, unowned collision, crash recovery, deselection, and interactive retirement against a stub host CLI.
- [ ] 5.3 Run `make spec-check`, `make validate`, and the applicable E2E gate and verify all required witnesses execute and pass.
- [ ] 5.4 Run `openspec archive target-profile-register --yes` as the final commit of the implementation pull request.
