## Context

Target profiles deliver curated host packages under explicit user consent and durable ownership authority. Place delivery (whole files and keyed aggregates) already uses immutable package generations under `$XDG_STATE_HOME/agent-marketplace/packages/<64-hex>/`, `dependencytxn` exact-state journals, single-store durable ownership records, canonical executable SHA-256 approval receipts, and interactive `target retire <installation-id>`.

Register delivery extends this engine to host applications whose extensions are activated via a host CLI (`register`, `unregister`, `inventory`) rather than direct placement into host directories.

## Goals / Non-Goals

**Goals:**
- Support declarative `deliver: register` kinds in `agent-marketplace.io/target-profile/v1` without shell interpolation or target-specific Go code.
- Guarantee fail-closed ownership: live host inventory is always inspected before and after every mutation, and neither ID presence nor a path under the package store proves ownership on its own.
- Guarantee crash-safe recovery from durable exact previous/desired state journals, with read-only commands refusing pending journals without replaying or invoking host executables.
- Prevent CLI flag injection via option-like installation IDs and prevent unverified host command execution.
- Keep host-side enable/disable state host-owned and require explicit interactive retirement for disabled targets or removed profiles.

**Non-Goals:**
- No second package store or second ownership database.
- No assumption that external host CLIs provide atomic or conditional compare-and-swap inventory updates.
- No blind retry or destructive rollback when live inventory shows an unexpected path.
- No implicit unregister on `target disable`, profile removal, or approval loss.
- No place-mode file publication changes, Windows support, or release/merge to `main`.

## Decisions

### 1. Shared immutable package-generation store and GC reference scanning
Register generations reuse `$XDG_STATE_HOME/agent-marketplace/packages/<64-hex>/` under `WithPackagesLock` with a domain-separated key (`agent-marketplace/register-generation/v1`) incorporating target ID, profile source ID, profile revision digest, package content digest, delivery mapping digest, and validated registration ID.

Garbage collection extends its live-reference set to include committed register ownership records and pending register transaction journals (both previous and desired generation keys). Any generation still referenced by another installation, committed ownership, or a pending journal is preserved. A path pointing under `packages/` is never treated as ownership proof without a matching durable ownership record.

### 2. Strict registration ID grammar and argv template safety
Registration IDs extracted from the declared `identity` source must match `^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`. IDs starting with `-` or `.`, empty IDs, IDs containing whitespace, path separators, NUL, or control characters, and overlong IDs are rejected at validation/planning time before staging, journaling, or executing any host command.

Profile `register`, `unregister`, and `inventory` argv lists are literal string arrays executed directly without a shell. `{path}` (in `register`) and `{id}` (in `unregister`) must each appear as a standalone argv element, never concatenated into an option flag. `{path}` is always the canonical absolute generation path under `packages/`.

### 3. Live inventory classification and concurrent external mutations
All register transitions for a target are serialized under the existing per-root advisory lock. Before executing `register` or `unregister`, live `inventory` is queried and parsed against the declared `items`, `id`, and `path` fields:
- **Install:** ID must be absent from live inventory. Any existing entry (even pointing under `packages/`) is an unowned collision and refuses before journaling or execution.
- **Upgrade:** ID must be present at the exact canonical path recorded in durable ownership. Missing or differing paths refuse untouched.
- **Unregister / Retire:** ID must be present at the exact canonical path recorded in durable ownership. Differing paths refuse untouched.

After executing `register` or `unregister`, live `inventory` is re-queried:
- **Exact desired state** (canonical desired generation path for install/upgrade; exact absence for unregister): commit durable ownership, clear the journal, and release unreferenced generations.
- **Exact previous state** (host command failed or had no effect): retain the pending journal and report failure; a later mutating `sync` may recover and retry after re-verifying executable authority and live inventory.
- **Unexpected state** (concurrent external mutation or host divergence): retain the pending journal, do not retry, do not unregister, and report `target.register.unexpected-inventory-path`.

### 4. Host-side enable/disable semantics
Host-side plugin enable/disable state is strictly host-owned. Register inventory tracks `(id, path)` only; Agent Marketplace does not read, toggle, or reconcile host enable flags and does not treat host-side disable as drift or ownership loss. `agent-marketplace target disable <target-id>` disables Agent Marketplace management of the target without calling `unregister`.

### 5. Explicit retirement after profile change or removal
Disabling a target, removing its profile from configuration, or invalidating its approval never implicitly unregisters existing host registrations. `agent-marketplace target retire <installation-id>` (interactive TTY `yes` required, `--yes` rejected) is the explicit retirement path. It verifies live inventory matches the exact recorded owned generation path and re-verifies the approved executable's canonical path and SHA-256 before running `unregister`, then confirms exact absence before committing removal and allowing GC. If the profile was removed or the approved executable is missing or changed, retirement refuses cleanly without running an unverified command or dropping ownership state.

### 6. Journaled crash recovery
Register intents live in the existing `dependencytxn` journal directory and record the installation ID, registration ID, profile identity/revision, approved executable canonical path and SHA-256, previous canonical path and generation key, desired canonical path and generation key, and transition kind (`install`, `upgrade`, `unregister`, `retire`). Read-only commands (`status`, `sync --check`, `sync --locked`) detect any pending register journal and return `dependency.recovery-required` without invoking host commands or replaying transitions. Mutating recovery re-verifies executable authority and inspects live inventory:
- Live inventory == desired state: complete ownership commit and clear the journal without re-running the host command.
- Live inventory == previous state: retry only if authority and selection/retirement intent remain valid; otherwise stop safely while retaining evidence.
- Live inventory == unexpected state or inventory/executable unavailable: stop with journal and generations intact.
