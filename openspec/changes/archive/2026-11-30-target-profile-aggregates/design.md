## Context

Target-profile place delivery (`target-profile-place`, `herdr-app-target`) already binds every installed package to a canonical target root, an explicit approval receipt, and durable ownership state under `$XDG_STATE_HOME/agent-marketplace`. Compiled harness targets (Devin, Codex, Gemini) already reconcile owned entries in shared JSON/TOML aggregate files through `internal/ownership`, using format-preserving patchers, mandatory safety backups, and `dependencytxn` journals.

Target-profile aggregates bridge these two mechanisms so uncompiled application profiles can declare shared JSON files without inventing a second ownership store or weakening containment, collision, or crash-recovery guarantees.

## Goals / Non-Goals

**Goals:**
- Let target profiles declare exact shared JSON aggregate files, container allowlists, fragment filenames, and per-aggregate `on_edit` policy (`cede` or `restore`).
- Support fragment-only packages (such as `herdr-app/shortcuts`) and mixed file+fragment packages (`herdr-app/mod`, `herdr-app/layout`, `herdr-app/icons`).
- Reuse the single durable `internal/ownership` record (`Record.Files[aggregateFile]`), safety backup policy, and `dependencytxn` journaled publication per canonical root.
- Settle exact key identity, edit/delete/reset cede semantics, re-add rules, unkeyed-list exclusion, and whole-set conflict refusal before mutation.

**Non-Goals:**
- Register delivery mode or host command execution for aggregates.
- Windows path or profile support.
- Whole-file replacement of shared host configuration files.
- A second ownership database or inferring ownership from matching bytes.
- Automatic adoption of unmanaged entries during `sync`.

## Decisions

### 1. Profile and import schema extensions
Target profiles (`agent-marketplace.io/target-profile/v1`) gain an optional top-level `aggregates:` map and per-kind `aggregates:` list:

```yaml
aggregates:
  keys:
    file: keys.json
    format: json
    fragment: keys.json
    containers: ["global", "terminal", "layout:*", "mod:*"]
    on_edit: cede
  programs:
    file: programs.json
    format: json
    fragment: programs.json
    containers: ["programs"]
    on_edit: restore
kinds:
  mod:       {deliver: place, into: [mods/], aggregates: [keys], verify: initial-load}
  layout:    {deliver: place, into: [layouts/, mods/], support_files: [review-prompt.md], aggregates: [keys]}
  theme:     {deliver: place, into: [themes/]}
  icons:     {deliver: place, into: [icons/], aggregates: [programs]}
  shortcuts: {deliver: place, aggregates: [keys]}
```

- Every aggregate `file` must be a clean, non-escaping relative path under the target root (no `..`, no absolute path, no symlink escape).
- `format` is strictly `json` (reusing the existing format-preserving JSON/JSONC patcher).
- `containers` is a non-empty allowlist of exact container names (`global`, `programs`) or single-segment prefix wildcards (`layout:*`, `mod:*`). Any fragment container outside this allowlist—including unkeyed lists such as `programs.json`'s `shells` and `interpreters`—is refused during import/validation.
- `on_edit` must be explicitly `cede` or `restore`.
- Target-import manifests (`agent-marketplace.io/target-import/v1`) add optional `fragments: [{aggregate: <name>, source_path: <path>}]`. A kind with `aggregates:` and no `into:` may have empty `mappings:` when `fragments:` is non-empty (fragment-only packages).

### 2. Single ownership store and generic entry identity
- Add `KindProfileEntry EntryKind = "profile-entry"` to `internal/ownership`.
- Entry identity is `(KindProfileEntry, container, key)` inside `Record.Files[aggregateFile]`, with `IdentityDigest = sha256("profile-entry/v1\x00" + container + "\x00" + key)` and `ValueDigest = sha256(canonicalEntryBytes)`—preserving the non-secret invariant (no raw user payload bytes are stored in ownership state).
- Each entry records the owning place package ID and profile binding digest so selective retirement and conflict checks stay tied to the exact installation and profile.
- Existing `PlacePackages` and `Files` continue to live in the same `Record` per canonical root and advance in the same journaled transaction.

### 3. `on_edit` lifecycle: `cede`, `restore`, deletion/reset, and re-add
- **`on_edit: restore`** (e.g. `programs.json`):
  - If a proven-owned entry's current digest differs from `ValueDigest`, `sync` restores the desired value.
  - If the entry (or the whole aggregate file) was deleted by the user, `sync` restores the desired owned entries.
  - On deselection or retirement, an unchanged owned entry is pruned; an edited owned entry is preserved byte-for-byte and reported as ceded.
- **`on_edit: cede`** (e.g. `keys.json`):
  - **User edit:** When a proven-owned entry's current digest differs from `ValueDigest`, `sync` removes it from active owned entries, preserves the user's bytes untouched, records a durable ceded tombstone `(package_id, aggregate_file, container, key)`, and reports the entry as ceded.
  - **User delete or file reset:** When a proven-owned entry is absent from the file, or the entire aggregate file was deleted or moved aside (such as the Herdr app escape hatch), `sync` removes it from active owned entries, records a durable ceded tombstone, and does **not** re-add it.
  - **Subsequent syncs and upgrades:** While a ceded tombstone exists for `(package_id, aggregate_file, container, key)`, `sync` skips that entry without overwriting, re-adding, or reporting a collision error.
  - **Re-add after cede:** `sync` never silently re-adopts or re-adds a ceded entry. Removing/deselecting the package clears its ceded tombstones; reinstalling the package then adds the entry only if the key is absent on disk (if the user's edited value still occupies that key, it is treated as an unmanaged collision and refused without adoption).

### 4. Whole-set conflict resolution before mutation
- Before mutating any placed file or aggregate file for a target root, plan the full desired set across all selected packages:
  1. **Cross-package conflict:** If two selected packages claim the same `(aggregate_file, container, key)`, refuse **both** packages deterministically (sorted by package ID, independent of iteration order) before any filesystem or ownership write.
  2. **Unmanaged collision:** If an existing unmanaged entry occupies `(aggregate_file, container, key)` (even when its bytes match the desired value), preserve the existing entry byte-for-byte, refuse the colliding package as a whole unit (neither its placed files nor its aggregate entries are written), and never adopt it.
  3. **Malformed aggregate JSON:** Refuse mutations to that aggregate (and dependent packages) without truncating or rewriting the existing file.

### 5. One-time Herdr `keys.json` host-behavior warning
- Herdr App treats any modification to `keys.json` as making the whole file user-owned and stops adding new default shortcuts on upstream app upgrades.
- Record a non-secret per-root flag in the ownership record when `keys.json` is first created or mutated by Agent Marketplace, and emit a one-time diagnostic warning explaining this host behavior on that first mutation.

### 6. Journaled publication, safety backups, and crash recovery
- Every aggregate file mutation takes a mandatory raw-byte safety backup (retaining the five newest per file, matching Devin/Codex policy) and executes inside the existing `dependencytxn` journal alongside any placed-file and ownership-state updates. Retention runs after confirmed native publication. Definite refusals do not displace retained backups.
- Read-only commands (`status`, `sync --check`) detect pending journals and return `dependency.recovery-required` without replaying writes.
- Recovery-capable commands complete or safely unwind the recorded journal before validating fresh inputs and applying new mutations.

## Risks / Trade-offs

- **Whole-package refusal on aggregate collision** prevents half-installed mods (files placed without their shortcuts) and keeps package state atomic at the planning level, at the cost of requiring the user to resolve a key conflict before that package installs. Valid sibling packages without conflicts still succeed.
- **Ceded tombstones in ownership state** add a small non-secret list of `(package_id, file, container, key)` tuples per canonical root, avoiding repeated collision noise on every `sync` after a user rebinds a shortcut. Removing the package prunes its tombstones cleanly.
- **Profile digest change:** Extending the built-in `herdr-app` profile changes its SHA-256 revision digest; existing assessments and approval receipts stay exact-digest-bound as required by `target-profile-place`.
