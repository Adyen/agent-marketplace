# Target profiles (desktop app extensions)

Target profiles let `agent-marketplace` install extensions for non-harness
desktop apps (such as Herdr App mods, layouts, themes, icons, and shortcuts)
into the application's own directory with durable ownership tracking instead of
harness compilation.

The CLI ships one built-in profile: **`herdr-app`** (Herdr App). Other profiles
come from a Git repository, local directory, or hosted Marketplace.

## Key rules before starting

- **Machine scope only:** select target-profile packages in user
  (`~/.agents/config.yaml`) or organization (`/etc/agent-marketplace/config.yaml`)
  config. Repository and personal-local configs cannot select them.
- **Dot form in config and CLI:** use `<target>.<kind>/<name>` in
  `~/.agents/config.yaml` and `resource verify` (for example
  `herdr-app.mod/cc-toast`, `herdr-app.layout/alex`).
- **Edit config directly:** `agent-marketplace install` does not support scoped
  resource packages; add them under `sources:` and `resources:` in
  `~/.agents/config.yaml`.
- **Fail-closed ownership:** `sync` never overwrites or adopts pre-existing
  unmanaged files or unmanaged entries in shared JSON files (`keys.json`,
  `programs.json`), even when the bytes match.
- **Interactive approval is human-only:** `agent-marketplace adapter trust`
  and `adapter retire` require typing `yes` in a real terminal (`--yes` and
  non-TTY stdin are refused). An AI agent prepares config and collision cleanup,
  then hands those terminal commands to the user.

## Guided workflow: install or adopt a resource package

Walk an unfamiliar user through these steps in order.

### 1. Inspect available profiles and verify the target folder

```bash
agent-marketplace adapter list
agent-marketplace adapter show herdr-app
```

Confirm the target app directory exists (on macOS, `~/.config/herdr-app`; on
Linux, `$XDG_CONFIG_HOME/herdr-app` or `~/.config/herdr-app`):

```bash
mkdir -p ~/.config/herdr-app
```

### 2. Select the source and packages in `~/.agents/config.yaml`

Merge the source and package selections into `~/.agents/config.yaml`. Keep
existing `harnesses:` or `targets:` entries and leave `herdr-app` **out** of
that list until approval succeeds.

**Local directory source** (live, no lock, uses built-in `herdr-app` profile):

```yaml
sources:
  my-herdr-mods:
    directory: /absolute/path/to/registry   # contains resources/herdr-app/...
resources:
  my-herdr-mods:
    include:
      - herdr-app.mod/cc-toast
      - herdr-app.layout/alex
```

**Git source** (pinned in `~/.agents/lock.yaml`):

```yaml
sources:
  team-herdr:
    git: git@gitlab.example.com:team/herdr-mods.git
    ref: main
    path: resources                         # optional subdirectory
resources:
  team-herdr:
    include:
      - herdr-app.mod/cc-toast
```

**Hosted Marketplace source** (exact revision required):

```yaml
sources:
  hosted:
    marketplace: https://marketplace.example.com
resources:
  hosted:
    include:
      - tools/adapter/example-app: {revision: "sha256:<profile-digest>"}
      - tools/example-app.mod/sample: {revision: "sha256:<package-digest>"}
```

For any non-builtin profile supplied by a Git or local-directory source, also
include `target-profile/<target-id>` alongside its packages.

For Git or hosted Marketplace sources, run `agent-marketplace sync` once while
the target is still disabled to write the exact lock pin and cache the profile.
Verify `agent-marketplace adapter list` now shows `pending-trust`.

### 3. Check and clear pre-existing unmanaged collisions

If the user previously installed mods manually or with another tool (such as
`hp.py` / `herdr-plugins`), preview collisions before syncing:

```bash
agent-marketplace resource validate \
  --adapter builtin:herdr-app \
  --resource /path/to/resources/herdr-app/mod/<name> \
  --destination ~/.config/herdr-app
```

If collisions exist:
1. Back up the conflicting mod/layout files and `keys.json` (for example under
   `~/.config/herdr-app/backups/`).
2. Remove only the conflicting unmanaged files and only the conflicting key
   bindings from `keys.json` (keep all unrelated bindings and top-level asset
   folders).
3. Re-run `resource validate --destination ~/.config/herdr-app` and confirm
   `Destination conflicts: none`.

### 4. Approve in a terminal (user step)

Ask the user to run this command directly in their terminal and type `yes`:

```bash
agent-marketplace adapter trust herdr-app
```

It prints the exact approval binding (OS, profile digest, canonical root, state
root, command roles, host executable digest, and `installation_id`). Approval
does not enable the target or write any package files. Save the printed
`installation_id` for `resource verify` and `adapter retire`.

### 5. Enable and sync

```bash
agent-marketplace adapter enable herdr-app
agent-marketplace sync
```

`adapter enable` adds `herdr-app` to the user's `harnesses:` / `targets:` list.
`sync` places the files, merges `keys.json` / `programs.json` fragments,
records durable ownership under `$XDG_STATE_HOME/agent-marketplace`, and runs
the profile's `initial-load` check (`herdr-app check <root>/mods/<name>`).

## Day-2 operations

```bash
agent-marketplace adapter list [--json]
agent-marketplace adapter show <target-id> [--json]
agent-marketplace sync --check                # read-only; flags target.place.out-of-sync
agent-marketplace status                      # shows placement, drift, and verification separately
agent-marketplace resource verify <target>.<kind>/<name> --installation <id>
agent-marketplace adapter disable <target-id>  # stops syncing; keeps files and approval
agent-marketplace adapter retire <installation-id>  # TTY yes; removes unchanged owned files
```

- **Local edits:** editing an owned file reports drift and holds upgrades for
  that package as a unit rather than clobbering your edits. In shared JSON
  aggregates, `keys.json` uses `on_edit: cede` (your edit wins permanently) and
  `programs.json` uses `on_edit: restore` (`sync` restores the package value).
- **Clean removal:** run `adapter disable <target-id>` first so a later `sync`
  does not reinstall, then run `adapter retire <installation-id>` in a terminal.
  Retirement deletes only unchanged owned files and proven-owned aggregate
  entries; edited and unmanaged bytes stay intact.

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| `target.approval.root-alias` | `~/.config` or the target root crosses a symlink. Set `HERDR_APP_HOME` to the canonical path under your canonical home or XDG config directory and keep it exported. |
| `pending-trust` returns after upgrade | The profile changed, target root moved, or the `herdr-app` executable's SHA-256 digest changed. Re-run `agent-marketplace adapter trust herdr-app` in a terminal. |
| `place upsert refused` or `aggregate key collides with an unmanaged entry` | An unmanaged file or JSON key already exists at the destination. Back it up and remove the unmanaged entry, then rerun `sync`. |
| `adapter list` shows `not-selected` | No user/org source selects a package (or profile) for that target, or the selection was placed in a repo/local config instead of `~/.agents/config.yaml`. |
| `resource verify` refuses to run | Package files drifted on disk, or `--installation` does not match the current approved root. Check `agent-marketplace status`. |
| `dependency.recovery-required` | A previous `sync` was interrupted mid-write. Run a plain writing `agent-marketplace sync` to finish recovery. |

## Authoring or sharing packages

To package your own Herdr mods, layouts, themes, or custom target profiles for
others to install, use the **`target-package-authoring`** skill
(`skills/target-package-authoring/SKILL.md`).
