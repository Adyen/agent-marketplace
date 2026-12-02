## Why

Target profiles currently support `deliver: place` (whole-file placement and keyed aggregate entries) for host applications whose extensions are loaded from directories. Some host applications instead require extensions to be registered through a host CLI that maintains its own inventory (for example, linking a plugin directory and unlinking it by installation ID).

Without a journaled register delivery mode, host CLI transitions would risk overwriting unmanaged same-ID registrations, adopting unrelated files merely because they live under the package store, losing track of mid-flight upgrades across crashes, or passing option-like installation IDs as CLI flags to host executables.

## What Changes

- Extend target-profile declarations (`agent-marketplace.io/target-profile/v1`) to support `deliver: register` kinds with explicit `identity`, `register`, `unregister`, and `inventory` command definitions, and extend approval command roles to cover `inventory`, `register`, and `unregister` bound to the approved canonical executable path and SHA-256 digest.
- Reuse the shared immutable package-generation store with a domain-separated register generation key (`agent-marketplace/register-generation/v1`), and extend garbage collection to retain generations referenced by committed register ownership, pending register journals, or other installations while never treating path-under-store alone as ownership proof.
- Enforce strict registration ID validation (non-empty, leading ASCII alphanumeric, no leading `-` or `.`, no whitespace/path separators/control characters) and standalone `{id}` / `{path}` argv elements before staging, journaling, or invoking any host command.
- Add exact-state register transaction journals recording previous and desired canonical paths, generation keys, approved profile revision, and executable digest:
  - Pre-command live inventory must confirm exact absence (for install) or exact recorded owned path (for upgrade or unregister); any other registration refuses untouched.
  - Post-command live inventory must confirm the exact desired canonical path (or exact absence for unregister) before committing durable ownership and clearing the journal.
  - Failed transitions that leave the previous state stay pending for subsequent recovery retry; unexpected post-command paths halt pending with `target.register.unexpected-inventory-path` without retry or destructive rollback.
  - Read-only commands refuse pending register journals with `dependency.recovery-required` without invoking host commands or replaying transitions.
- Keep host-side enable/disable state strictly host-owned (tracking `(id, path)` only) and never implicitly unregister on `target disable`, profile removal, or consent loss; require explicit interactive `target retire <installation-id>` with live inventory and verified approved executable checks.

## Capabilities

### New Capabilities
- `target-profile-register`: Journaled `deliver: register` lifecycle for target profiles—schema and approval bindings, option-like ID rejection, shared immutable package generations, live inventory ownership classification, host-owned enable state, crash recovery, deselection unregister, and explicit interactive retirement.

### Modified Capabilities
- `resource-installation`: Add register-mode installation and upgrade lifecycle bound to approved executables and live inventory confirmation.
- `resource-removal`: Add register-mode deselection unregister and explicit interactive retirement bound to recorded installation IDs and live inventory confirmation.
- `backup-recovery`: Cover register-mode transitions with exact-state previous/desired transaction journals and read-only refusal without replay.
- `marketplace-delivery-security`: Enforce canonical executable SHA-256 re-verification, standalone argv substitution, and option-like registration ID rejection before any register-mode host command executes.

## Release note

Target profiles now support journaled `register` delivery for host CLIs, staging immutable package generations and verifying live host inventory, approved executable digests, and durable ownership records across install, upgrade, unregister, retirement, and crash recovery.

## Impact

- Affected areas: target-profile schema and approval binding, shared package-generation store and garbage collection, dependency transaction journaling and recovery, durable ownership records, `target retire` CLI workflow, and end-to-end verification gates.
- Consumer configuration stays `apiVersion: agent-marketplace/v4`; no consumer config migration is required.
- Out of scope: place-mode redesign, Windows support, automatic unregister on target disable or profile removal, ownership inference from store path alone, or assuming atomic host inventory.
