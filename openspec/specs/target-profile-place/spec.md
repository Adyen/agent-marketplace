# target-profile-place Specification

## Purpose

Place delivery lets users select Marketplace packages for uncompiled application profiles, approve the exact host context, and safely deploy, verify, and retire owned installations.

## Requirements

### Requirement: Profiles are selected and locked by exact identity

A place target profile SHALL be selected and locked by its exact identity and full profile digest. Before any acquisition or write, the following MUST refuse with a diagnostic naming the profile:

- ambiguity between built-in and external profiles;
- an unsupported target ID;
- a malformed path;
- an invalid scope.

#### Scenario: Ambiguous or unsupported profiles refuse before writes

- **WHEN** a selection names a profile ID provided by both a built-in and an external source, or names an unsupported target ID
- **THEN** the command MUST refuse before acquisition and leave configuration, acquisition locks and target roots unchanged

### Requirement: Assessments bind the exact profile

A package assessment SHALL bind the package identity, its mapping and the exact full profile digest, both for online delivery and for offline delivery from cache. A stale or mismatched assessment MUST refuse before acquisition or writes.

#### Scenario: Assessment binds the exact profile online and offline

- **WHEN** a package was assessed against one profile digest and the selected profile's digest differs
- **THEN** online and offline `sync` MUST refuse that package before acquisition or writes, naming the package and the profile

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

### Requirement: Approval never relocates or deletes

Approval SHALL NOT authorize deleting files under any root other than the one it binds. When the resolved target root, a root alias, the target's home environment value or the XDG state root changes, placement MUST require a new approval. That approval describes a separate installation, and the old root MUST remain untouched.

#### Scenario: A changed root needs new approval and never relocates

- **WHEN** the resolved target root, a root alias, the target's home environment value or the XDG state root changes after approval
- **THEN** placement MUST refuse until a new approval is given, and the new approval MUST leave the old root's files untouched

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

### Requirement: Direct selection of an unusable target refuses

`agent-marketplace install` SHALL support guided installation of a scoped adapter resource in user scope. For an admitted and available adapter it SHALL resolve the exact adapter and resource, prompt for trust if necessary, lock the selection, enable the adapter, and sync. Trust SHALL bind the exact root and host context; declining trust or running without an interactive terminal when new trust is required SHALL refuse without writes. `--yes` MUST NOT grant adapter trust. An unavailable or policy-blocked adapter MUST refuse before acquisition or config and lock mutation. Malformed or repository-scope-ineligible authored selections MUST remain errors.

#### Scenario: Direct selection of a disabled target refuses without writes

- **WHEN** `install` would need to grant new trust to a disabled or untrusted adapter without an interactive terminal, or the adapter is unavailable or policy-blocked
- **THEN** it MUST refuse before acquisition and leave configuration and acquisition locks unchanged

#### Scenario: Malformed and repository-scope selections remain errors

- **WHEN** an authored selection is malformed, or a repository root selects a place target that is eligible only for the user scope
- **THEN** the command MUST refuse with an error rather than skip the selection

#### Scenario: Guided install trusts, enables, and syncs a scoped adapter resource

- **WHEN** a user installs a scoped adapter resource in user scope, its adapter is admitted and available, and the user types `yes` at the trust prompt
- **THEN** the command MUST record the exact trust binding, lock the selection, enable the adapter, and place the resource files

#### Scenario: Declining adapter trust leaves state unchanged

- **WHEN** a user declines the guided install trust prompt
- **THEN** the command MUST refuse without changing trust, configuration, locks, or installed files

### Requirement: Collections and headless sync skip unusable targets

A collection MAY keep known members for disabled or unavailable targets and SHALL report each skipped member with its reason. Headless `sync` MUST skip targets still waiting for consent, report a target diagnostic and continue independent work. `sync --check` MUST stay read-only and keep the existing strict-diagnostic exit policy. No change in consent, availability or environment MUST prune files.

#### Scenario: Collections keep and report skipped members

- **WHEN** a selected collection contains a member for an unavailable target
- **THEN** sync MUST keep the member selected, MUST NOT place it, and MUST report it as skipped with its reason

#### Scenario: Headless sync skips pending consent and continues

- **WHEN** non-interactive `sync` runs with one target pending approval and other selected resources
- **THEN** it MUST skip the pending target with a target diagnostic, complete the other work, and prune nothing for the pending target

### Requirement: Place planning refuses unowned collisions

Before any target publication, place delivery SHALL plan the complete desired package set. Any collision with an unowned existing file MUST refuse that package, even when the bytes match. Place delivery MUST NOT adopt any file.

#### Scenario: Identical unowned file refuses the package

- **WHEN** a package would place a file at a path that holds an unowned file with identical bytes
- **THEN** the package MUST refuse, the file MUST remain unowned and unchanged, and no other file of that package MUST be published

### Requirement: Place conflicts are deterministic whole-package refusals

Both colliders in a new/new conflict SHALL refuse, whatever the iteration order. An installed package that conflicts MUST keep its complete installed projection, and its new revision MUST refuse as a unit. Collision keys MUST compare path components as a trie, normalizing each component by NFD, Unicode case-folding, then NFC on all hosts.

#### Scenario: New/new conflicts refuse independent of order

- **WHEN** two newly selected packages claim the same normalized path, with either selection order, including a case-fold collision, an NFC/NFD twin, or a file against another package's directory prefix
- **THEN** both packages MUST refuse deterministically

#### Scenario: An installed package keeps its projection on conflict

- **WHEN** a new revision of an installed package conflicts with another owner
- **THEN** the installed files MUST remain unchanged, and the new revision MUST refuse as a unit

### Requirement: Paths being pruned stay reserved

A path that the plan removes SHALL stay reserved for its installed package until its prune completes, even after the ownership commit excludes it. A new package claiming such a path MUST refuse for that run.

#### Scenario: A deselected owner blocks a new claimant until pruned

- **WHEN** one package is deselected and a newly selected package claims one of its paths in the same run
- **THEN** the new package MUST refuse for that run

### Requirement: Oversized place journals refuse before staging

A package set whose fully marked worst-case journal would exceed the dependency journal size limit SHALL refuse before staging, so that no pending journal is unreadable.

#### Scenario: Oversized journal refuses before staging

- **WHEN** a package set's worst-case journal would exceed the dependency journal size limit
- **THEN** place delivery MUST refuse before creating any stage or target file

### Requirement: Place packages build as retained immutable generations

Place delivery SHALL build each package as an immutable generation in agent-marketplace state, outside every target root and the acquisition cache. Garbage collection MUST NOT remove a generation that a committed place projection or a pending place journal references.

#### Scenario: Generations stay referenced while needed

- **WHEN** garbage collection runs while a committed place projection or a pending place journal references a generation
- **THEN** that generation MUST NOT be removed

### Requirement: Place staging is journaled and outside the target root

Before creating the stage directory, place delivery SHALL write a durable dependency-journal intent recording the planned stage path (without a stage identity), payload manifest, generation key, ordered writes, journaled directory creations and root identity. Place delivery MUST create the place-stage directory under agent-marketplace state, outside the target root, and durably record the new directory's identity in the journal before writing any payload to the stage.

#### Scenario: Staging happens outside the target root

- **WHEN** a package is placed
- **THEN** no staging or temporary file MUST appear in the target root, and the stage MUST be under agent-marketplace state

### Requirement: Cross-filesystem place publication refuses

Before any target write, place delivery SHALL compare the staging filesystem with the effective target parent, or with its nearest existing ancestor inside the captured root when the parent does not exist, and refuse when they differ. An `EXDEV` rename MUST NOT fall back to copying.

#### Scenario: Cross-filesystem targets refuse before writes

- **WHEN** the staging filesystem differs from the target parent's, or from its nearest existing ancestor inside the root
- **THEN** placement MUST refuse before any target write and report the device mismatch, not `dependency.recovery-required`

#### Scenario: EXDEV after earlier writes stays pending without fallback

- **WHEN** a rename returns `EXDEV` after an earlier target write
- **THEN** the journal and stage MUST remain, no copy fallback MUST run, and later mutating recovery MUST refuse the same rename until the filesystem layout is resolved

### Requirement: Place directories are created and removed by recorded identity

Place delivery SHALL create missing directories only from the journaled list, marking each one before creating it and recording its identity afterwards. It MUST NOT create an application root, and a missing approved root MUST refuse before staging. A directory MUST be removed only when it is empty and `SameObject` with its recorded identity.

#### Scenario: Created directories are removed only when empty and identical

- **WHEN** a later transaction deselects a package whose directory was created by a recorded place transaction
- **THEN** the directory MUST be removed only if it is empty and `SameObject` with its recorded identity, and a non-empty directory, for example one holding a ceded edited file, MUST be retained with its record

#### Scenario: A missing approved root refuses

- **WHEN** the approved target root does not exist
- **THEN** placement MUST refuse before staging and create no directory

### Requirement: Place writes follow dependency order then commit and prune

Place delivery SHALL publish package files in dependency order, with mods before layouts. After all files are published it MUST commit ownership, and then prune stale files. Each removal is marked in the journal before it happens. Packages are pruned in reverse dependency order, with each package's files first and then its directories deepest-first.

#### Scenario: Dependent packages publish in order

- **WHEN** a layout and its required mod are placed together, and later both are deselected
- **THEN** the mod MUST be published before the layout, and the layout MUST be removed before the mod

### Requirement: Place roots are bound to their pinned identity

Place delivery SHALL pin the approved canonical root's directory identity when it admits the plan. Immediately before every publish or removal it MUST re-stat the named root and require `SameObject`; otherwise it MUST refuse with a generation conflict. Destination leaves and honored links MUST be revalidated before each publish or removal.

#### Scenario: A replaced root refuses publish and prune

- **WHEN** the approved root is renamed and a directory is recreated at its path between planning and writing
- **THEN** publication and pruning MUST refuse, and no file MUST be written or removed through the new directory

### Requirement: Only the recorded canonical root spelling carries ownership

Place mutation, ownership claims in status, and retirement SHALL refuse any root spelling that is not the recorded canonical root, including a case variant on a case-insensitive host, and an alias MUST NOT open a new empty ownership store. When the recorded XDG state root is unavailable, ownership MUST be reported as unavailable and mutation MUST refuse.

#### Scenario: A root alias or replaced destination symlink is not ownership proof

- **WHEN** a command addresses the root through an alias or a case-variant spelling, or a destination symlink is replaced between plan and write
- **THEN** mutation and ownership claims MUST refuse, and no redirected write or prune MUST happen

#### Scenario: Changed XDG state root reports ownership unavailable

- **WHEN** `XDG_STATE_HOME` changes and the recorded state root is unavailable
- **THEN** status MUST report ownership as unavailable, place mutation and retirement MUST refuse, and existing files MUST NOT be treated as a first installation

### Requirement: Pending place journals block other work

While a place journal is pending, read-only commands such as `status` and `sync --check` SHALL return `dependency.recovery-required` without replay, and any command other than the admitted recovery MUST refuse. A mutating sync MUST recover only the admitted transaction from its journal and recorded generations, before validating or planning new work.

#### Scenario: Read-only commands refuse a pending place journal without replay

- **WHEN** a crash leaves a place journal pending at any interruption point
- **THEN** `status` and `sync --check` MUST return `dependency.recovery-required` without changing any byte

### Requirement: Recovery before the first target write clears only exact stages

When no target write has happened and the planned stage path is absent, recovery SHALL clear the intent. If a stage is present without a matching recorded identity, recovery MUST stop and retain both stage and journal. Even when the identity matches, recovery MUST remove the stage only if every present file is a byte prefix of its manifest entry; otherwise it MUST stop and retain both stage and journal. Recovery MUST NOT resume publication.

#### Scenario: Incomplete staging is cleared, never resumed

- **WHEN** a crash happens after the first stage file, or after staging completes but before the first target write
- **THEN** mutating recovery MUST clear an exact transaction-owned stage and its intent without publishing, and if one stage byte is replaced it MUST stop with the stage and journal intact

### Requirement: Recovery completes only the exact recorded prefix

After some target writes, recovery SHALL complete the recorded prefix of directory creations and publications only while each destination is exactly its old or intended generation. It MUST recopy absent stage files from the retained generation, checking each digest and mode before publishing. A marked directory that is present without a recorded identity, or that is not `SameObject`, MUST stop recovery and be retained.

#### Scenario: A partially published prefix completes exactly

- **WHEN** a crash happens after a published prefix, after a journaled directory creation, or after a stage file was deleted following the first publication
- **THEN** mutating recovery MUST complete exactly the recorded suffix, recopying absent stage files from the generation, and if one destination generation was changed it MUST stop without deleting any later file or evidence

#### Scenario: An unrecorded present directory stops recovery

- **WHEN** a crash happens after a directory creation was marked but before its identity was recorded, and a directory is present at that path
- **THEN** recovery MUST stop and retain the directory with the journal

### Requirement: Recovery commits ownership once

When all package files are published but ownership is not committed, recovery SHALL verify every published file against the journal and then commit the matching ownership generation exactly once. An interruption during the ownership-state rename MUST resolve to the state before or after it.

#### Scenario: Ownership commits once after full publication

- **WHEN** a crash happens after all package files were published but before the ownership commit, or during the ownership-state rename
- **THEN** recovery MUST commit the matching ownership generation exactly once, or recognize the committed new generation, without reacquiring packages

### Requirement: Prune recovery removes only recorded stale generations

During prune recovery, a stale file SHALL be removed only when its bytes and parent match the recorded old generation. A marked absent entry counts as removed; an unmarked absent stale file MUST stop recovery. An edited stale file MUST be left in place and reported as a retained user file.

#### Scenario: Prune recovery treats marked and unmarked absences differently

- **WHEN** a crash happens during pruning after one removal was marked, and another stale file is absent without a mark
- **THEN** the marked absent entry MUST count as removed, and the unmarked absent file MUST stop recovery with the journal intact

#### Scenario: Edited stale file survives prune recovery

- **WHEN** a stale file is edited and a crash happens before its prune
- **THEN** recovery MUST leave the edit in place and report it as a retained user file

### Requirement: Recovery stops name their evidence and never guess

Every recovery stop SHALL name the journal path and the stage, directory or destination path where it stopped, both in `status` and in the mutating error. Recovery MUST NOT infer ownership from matching content, MUST NOT delete a stage, target or journal whose generation differs from its record, and MUST NOT run host code.

#### Scenario: A recovery stop names its paths

- **WHEN** recovery stops on a changed destination
- **THEN** `status` and the mutating error MUST name the journal path and the destination path, and no file MUST be removed

### Requirement: Edited and deleted package files keep the projection

When any member of an installed package is edited or deleted outside a crash, sync SHALL keep that package's entire current projection, MUST NOT recreate or partly refresh any file, and MUST report the change as drift. An upgrade that finds such a change MUST keep the complete old projection and refuse the new revision as a unit.

#### Scenario: Edited file keeps the whole package and blocks upgrade

- **WHEN** one installed package file is edited and a newer package revision is selected
- **THEN** sync MUST keep every installed file of that package, report the edit as drift, and refuse the new revision as a unit

#### Scenario: Deleted file is treated as an edit

- **WHEN** a user deletes one installed package file and runs sync with no pending journal
- **THEN** sync MUST NOT recreate the file, MUST keep the other files, and MUST report the deletion as drift

### Requirement: Deselection retires owned files and cedes changed ones

On deselection, an unchanged file SHALL be removed only when its bytes and parent match the recorded generation. Edited files MUST be left byte-for-byte and ceded from ownership, and deleted paths MUST be ceded. Matching bytes at an unowned path, or a prior package name, MUST NOT cause adoption.

#### Scenario: Deselection retires owned files and cedes edits

- **WHEN** a package with one edited file and one deleted file is deselected
- **THEN** unchanged owned files MUST be removed, the edited file MUST remain byte-for-byte, both paths MUST be reported as ceded, and neither MUST be re-adopted later

### Requirement: Initial-load verification results are recorded per generation

After successful publication, ownership commit and pruning finish for all approved Place work admitted to a sync invocation, sync SHALL run the approved initial-load checks. If publication, ownership commit or pruning fails for any admitted Place root, no initial-load check from that invocation SHALL run. A selected target skipped as unusable is not admitted and MUST NOT block the barrier. After the journal clears, sync MUST record each completed check result in one ownership-state update: pass or fail against the exact profile, package generation, check identity and host version. A committed generation with no recorded result is verification-pending.

#### Scenario: Crash recovery leaves verification pending, distinct from edits

- **WHEN** recovery completes a pending publication, and separately a user later edits an installed file
- **THEN** recovery MUST leave verification pending, and status MUST report the edit as drift, without labeling either event as the other

#### Scenario: A failed Place root defers checks for admitted work

- **GIVEN** one sync invocation admits Place work for roots A and B
- **WHEN** publication for B fails while A's publication could otherwise complete
- **THEN** no approved initial-load check from that invocation MUST run, and A MUST remain verification-pending

#### Scenario: Completed check outcomes preserve pass and fail evidence

- **GIVEN** all admitted Place roots publish, commit ownership and prune successfully
- **WHEN** one approved initial-load check fails and another passes
- **THEN** the checks MUST run only after the admitted work is complete, and status MUST retain the failed and passed results against their exact generations

#### Scenario: A skipped unusable target does not block the admitted-work barrier

- **GIVEN** one admitted Place root has an eligible failed or pending check and another selected target is skipped as unusable
- **WHEN** sync runs
- **THEN** the admitted root's check MUST run and the skipped target MUST NOT block it

### Requirement: Failed verification keeps files and retries

A failed check SHALL keep the placed projection and its generation reference and MUST NOT roll files back. The next mutating sync MUST retry a failed or pending check against unchanged files, and a later user edit MUST be reported as drift, not as a failed check. Recovery and read-only commands MUST run no host code, and read-only commands MUST report recorded results.

#### Scenario: Failed verification keeps files and retries

- **WHEN** the approved check fails after placement
- **THEN** the package files and ownership MUST remain, `status` MUST report the failure without running code, and the next mutating sync MUST retry the check

### Requirement: Target verify runs only the named approved check

`resource verify <locator> [--installation <installation-id>]` SHALL run only the named trusted check and, when declared and trusted by the adapter, its `version_probe`, and record exact revisions, host-version status, the result and its evidence source, without installing, activating or repairing anything. When `--installation` is omitted, the CLI MUST infer the ID only when the adapter has exactly one recorded installation in the current state root. Whether explicit or inferred, the ID MUST match the current trusted root. When resource files have drifted, it MUST report the drift and refuse without running a check or writing anything.

#### Scenario: Target verify refuses drifted files without running checks

- **WHEN** `resource verify` runs for an installation whose files include an edit
- **THEN** it MUST report the edited path as drift and refuse, run no host command, and write no result, config, lock, trust, ownership or target file

#### Scenario: Target verify runs only the named check

- **WHEN** `resource verify <locator> --installation <id>` runs for an unchanged installation whose adapter declares no `version_probe`
- **THEN** it MUST run only that trusted check, record its exact revisions, `unknown` host-version status, result and evidence source, and install, activate or repair nothing

#### Scenario: Resource verify infers active installation ID

- **WHEN** `resource verify <locator>` runs without `--installation` and the adapter has exactly one recorded installation in the current state root, unchanged and under the current trusted root
- **THEN** it MUST infer the active installation ID for that adapter, run only the named trusted check, and record the verification result

### Requirement: Marked file mutations must be durable before recovery advances

During mutating Place recovery, a marked regular-file or ownership publication whose only matching generation is intended and whose stage is absent SHALL sync the verified effective destination parent before completion. A marked regular-file prune with an absent leaf SHALL sync its verified parent before completion. Sync failure MUST leave the operation pending without advancing progress; retry MUST finish without repeating the mutation. Genuine no-ops and read-only inspection are exempt.

#### Scenario: Marked file mutation retries parent sync

- **WHEN** a marked file publication, ownership publication, or regular-file prune has the visible result described above and the verified parent sync fails during recovery
- **THEN** recovery MUST return the sync error with the same pending operation and completed count, and a later successful sync MUST allow recovery to finish without repeating the mutation

### Requirement: Place package acquisition requires indexed prerequisites

Online and cache-only Place package acquisition MUST require a known prerequisite array before reading or publishing package archive bytes. An explicit empty array is known; absent or `null` prerequisites are unknown and MUST refuse without writing cache data.

#### Scenario: Online package acquisition requires indexed prerequisites

- **WHEN** an otherwise eligible exact Place revision has absent or `null` prerequisites
- **THEN** acquisition MUST refuse before requesting its archive or writing package cache data

#### Scenario: Cache-only unknown prerequisites refuse before archive reads

- **WHEN** a locked Place package has missing or `null` cached prerequisite metadata
- **THEN** cache-only acquisition MUST refuse with `marketplace.cache.place-prerequisites-missing` before reading its archive
- **AND** it MUST instruct the user to re-fetch online

#### Scenario: Explicit indexed-empty prerequisites allow offline acquisition

- **WHEN** a locked Place package has cached `requires: []` and its other lock-bound evidence is valid
- **THEN** cache-only acquisition MUST accept the known-empty declaration and verify the cached archive

### Requirement: CLI and TUI status surface place manual setup and unmet prerequisites distinctly
Local CLI `status` and TUI target/package inspection views SHALL display pending `manual_setup` instructions, unmet package prerequisites, verification scope/result, and drift as separate fields for installed place packages.

#### Scenario: Status distinguishes placement, manual setup, prerequisites, and drift
- **WHEN** an installed place package declares `manual_setup` entries or has an unmet prerequisite
- **THEN** CLI `status` and the TUI package detail view show the pending manual setup entries and unmet prerequisites separately from placement, verification, and file drift
- **AND** neither empty manual setup nor a passing initial-load check is presented as functional readiness

#### Scenario: TUI guides Herdr target selection, approval status, and collision remediation
- **WHEN** a user inspects an approved or colliding `herdr-app` place package in the real terminal TUI
- **THEN** the TUI displays local target/root/installation status, verification outcome, pending manual setup, and non-destructive collision remediation instructions without adopting or overwriting unmanaged files

### Requirement: Explicit target verify probes approved host version consistently
When an adapter declares a trusted `version_probe`, `resource verify` SHALL probe and record the host version and verified-range status consistently with `sync` alongside the named verification check result.

#### Scenario: Target verify records probed host version status
- **WHEN** a user runs `resource verify <adapter-id>.<local-kind>/<name>` (with or without `--installation <id>`) for an adapter with a trusted `version_probe`
- **THEN** the command runs the trusted version probe and named check and records the detected host version and verified-range status in both output and ownership state

### Requirement: Post-commit prerequisite reporting does not gate sync
If a reporting-only read cannot establish prerequisites after a Place root has committed successfully, sync SHALL warn that prerequisite evidence is unavailable for that target. It MUST NOT infer satisfaction or absence from the failure. The warning SHALL NOT stop independent sync work. Existing admission, commit, cancellation, and verification identity checks remain unchanged.

#### Scenario: Unavailable post-commit prerequisite evidence does not stop sync
- **GIVEN** a Place target has committed successfully
- **WHEN** its advisory prerequisite evidence cannot be read
- **THEN** sync reports a target-specific evidence warning and continues independent work without undoing placement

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

### Requirement: Direct Place selections respect machine-scope exclusions
A direct Git or directory Place package selection SHALL follow existing v4 source-bound exclusion precedence. A matching user exclusion MAY suppress an optional organization package selection from the same source location; exclusions MUST NOT suppress required selections or let repository or personal-local configuration affect machine Place delivery.

#### Scenario: User exclusions suppress optional matching direct packages
- **WHEN** a user configuration excludes a direct Git or directory Place package selected by an organization group from the matching source
- **THEN** sync MUST omit the optional package and retain a required selection
- **AND** exclusions from repository or personal-local configuration MUST NOT suppress the machine selection

### Requirement: Direct package delivery is limited to Place kinds
For enabled targets with an approved profile, sync and sync --check SHALL refuse a package selected directly from Git or a directory when the profile declares its kind as register-delivered. Hosted Marketplace register delivery remains unchanged.

#### Scenario: Direct register packages refuse sync and check
- **WHEN** an enabled and approved profile declares a register kind selected from a direct Git or directory source
- **THEN** sync and sync --check MUST report target.place.direct-register-unsupported without invoking the target host or publishing the registration

### Requirement: Direct source TUI collision inspection preserves available evidence
A direct package inspection failure MUST warn for the affected target without discarding whole-file collision evidence for unrelated targets with complete inputs. An aggregate fragment MUST NOT be reported as a whole-file destination collision; ownership of entries in a shared document does not claim the whole document.

#### Scenario: Missing direct package preserves unrelated collision guidance
- **WHEN** an approved target's direct package cannot be loaded and another approved target has complete inputs with an occupied unowned whole-file destination
- **THEN** the TUI MUST show the failed target's warning and the other target's non-destructive collision guidance

#### Scenario: Direct aggregate fragments are not whole-file collisions
- **WHEN** the TUI inspects a direct package that contributes entries to an existing shared aggregate
- **THEN** it MUST NOT label the shared document an unowned whole-file collision solely because it exists

### Requirement: Adapter resources are excluded from harness catalog selection and synced by mutating commands

Harness catalog selection (`catalog.SelectedResources`) SHALL ignore adapter-scoped resource requests (`<adapter-id>.<kind>/<name>`) and `adapter` requests rather than emitting unknown harness selections, including when a source mixes harness resources and adapter resources or runs outside place sync. Post-mutation sync paths (`update`, `install`, `remove`) and update selection/preview resolution SHALL enable adapter sync so enabled trusted adapters materialize their selected resources without spurious `unknown "<name>" was selected but not found` warnings.

#### Scenario: Mixed source omits adapter-scoped selections from harness catalog resolution

- **WHEN** a v4 source declares both harness resource includes (such as `skill/<name>`) and adapter-scoped resource includes (such as `herdr-app.mod/<name>`)
- **THEN** harness catalog selection MUST return only the harness resources and MUST NOT emit an `unknown` resource selection for the adapter-scoped entries

#### Scenario: Update syncs enabled trusted adapters without unknown selection warnings

- **WHEN** `agent-marketplace update` runs with an enabled, trusted adapter and selected adapter resources from a local directory source
- **THEN** `update` MUST materialize the selected adapter resources through adapter sync and MUST NOT emit `unknown "<name>" was selected but not found` warnings

### Requirement: CLI search discovers Marketplace adapters and scoped resources

`agent-marketplace search` SHALL advertise `adapter-place-v1` so Marketplace adapters and scoped resources appear in the results.

#### Scenario: Search lists adapters and scoped resources

- **WHEN** a user runs `agent-marketplace search` against a Marketplace serving adapters and scoped resources
- **THEN** the command MUST display those adapters and scoped resources without requiring manual HTTP headers

### Requirement: Adapter operations resolve a sole recorded installation

`resource verify` without `--installation` and `adapter retire <adapter-id>` SHALL resolve the unique recorded installation for that adapter in the current state root. They SHALL refuse when none exists. Existing explicit installation ID forms, trust checks, and retirement confirmation remain in force.

#### Scenario: Verify and retire default to the sole active installation and refuse ambiguity

- **WHEN** a user runs `resource verify` without `--installation` or `adapter retire <adapter-id>`
- **THEN** the command MUST resolve the sole recorded installation, or refuse and name the candidate installation IDs when multiple exist

### Requirement: Sync supports adapter-only configurations

`agent-marketplace sync` SHALL allow an enabled adapter without a coding-agent harness. Existing trust, ownership, and headless skipping rules remain in force.

#### Scenario: Adapter-only configuration syncs without coding-agent harnesses

- **WHEN** a user enables a trusted adapter with eligible resources and configures no coding-agent harnesses
- **THEN** `agent-marketplace sync` MUST deliver its selected resources without requiring an unrelated harness

### Requirement: Fresh state-root bootstrap and per-resource collision isolation

Adapter sync SHALL tolerate or safely bootstrap an absent state directory on fresh machines without failing unrelated harness sync, while continuing to fail closed on symlinked or group/world-writable state directories. An unowned file collision on one adapter resource SHALL NOT prevent clean sibling resources from syncing or hide them from the TUI.

#### Scenario: Fresh sync and partial collision isolation

- **WHEN** a user runs `sync` on a fresh machine with an untrusted adapter, then trusts the adapter and runs `sync` with one colliding resource alongside clean siblings
- **THEN** fresh `sync` SHALL succeed for skills and report `pending-trust`, and partial-collision `sync` SHALL place clean siblings while refusing the colliding path untouched

### Requirement: Complete adapter CLI visibility and concise drift-accurate status

`agent-marketplace adapter list` SHALL include configured local-directory and Git adapters alongside builtin adapters, `agent-marketplace list` SHALL surface configured and available adapter resources, and `agent-marketplace status` SHALL report adapter file drift accurately in its drift summary using adapter terminology with concise default output.

#### Scenario: Complete CLI adapter visibility and drift reporting

- **WHEN** a user configures local-directory adapters and adapter resources with one drifted file and runs `adapter list`, `list`, and `status`
- **THEN** `adapter list` and `list` SHALL include the configured adapters and resources, and `status` SHALL report adapter drift accurately with concise adapter terminology
