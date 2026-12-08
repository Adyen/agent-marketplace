# Deploy your first adapter resource

In this tutorial, you create a small local Herdr App mod, select it in your user configuration, approve your local Herdr App folder interactively, enable the target, sync and verify the package, and retire the installation cleanly.

## Before you begin

You need:

- `agent-marketplace` on your `PATH`, on macOS or Linux. See [Install](../install.md).
- An existing v4 user configuration at `~/.agents/config.yaml`.
- The `herdr-app` executable on your `PATH`.
- An existing Herdr App configuration directory: `~/.config/herdr-app` on macOS, or `$XDG_CONFIG_HOME/herdr-app` on Linux (falling back to `~/.config/herdr-app` when `XDG_CONFIG_HOME` is unset).

Confirm the CLI is ready and create the Herdr App directory if it does not exist yet:

```bash
agent-marketplace --version
mkdir -p ~/.config/herdr-app
```

If `~/.config` is a symlink on your machine, approval refuses it with `target.approval.root-alias`. Set `HERDR_APP_HOME` to the canonical path of the target directory (strictly below your canonical home or XDG config directory) and keep it set for the remaining steps.

## 1. Create a local package source

Create a temporary package directory with an `agent-marketplace.yaml` sidecar and a `payload/` folder:

```bash
SOURCE="$(mktemp -d)"
mkdir -p "$SOURCE/resources/herdr-app/mod/night-light/payload"
cat > "$SOURCE/resources/herdr-app/mod/night-light/agent-marketplace.yaml" <<'EOF'
adapter_id: herdr-app
kind: herdr-app/mod
name: night-light
files:
  - source_path: guide.md
    destination_path: mods/night-light/guide.md
EOF
cat > "$SOURCE/resources/herdr-app/mod/night-light/payload/guide.md" <<'EOF'
# Night light

Installed by agent-marketplace.
EOF
printf '%s\n' "$SOURCE"
```

Note the printed path for Step 2. Notice that the sidecar's `kind` uses the slash form (`herdr-app/mod`), while user-facing configuration locators use the dot form (`herdr-app.mod`).

## 2. Select the package in user configuration

Merge these entries into the existing `sources:` and `resources:` maps in `~/.agents/config.yaml`. Keep your existing `harnesses:` or `targets:` list and leave `herdr-app` out of it until you trust the adapter. Replace `/absolute/path/to/adapter-resources` with the path printed in Step 1:

```yaml
sources:
  local-apps:
    directory: /absolute/path/to/adapter-resources
resources:
  local-apps:
    include:
      - herdr-app.mod/night-light
```

Run `sync` once to validate the configuration:

```bash
agent-marketplace sync
```

Expected output includes `Errors 0`, and nothing is written to `~/.config/herdr-app` while `herdr-app` is disabled. Because this selection uses the built-in `herdr-app` profile and a local directory, no acquisition lock is created.

## 3. Approve, enable, and sync the target

Approve the `herdr-app` target interactively in a terminal:

```bash
agent-marketplace adapter trust herdr-app
```

The command prints the exact approval binding (OS, profile digest, canonical target root, state root, command roles, executable digest, and future `installation_id`) and asks for confirmation:

```text
Approval binding (no host commands will run; approval does not enable the target):
{
  ...
  "installation_id": "<installation-id>"
}
Type yes to trust:
```

Type `yes` and press Enter. Expected output:

```text
Target herdr-app approval recorded; future installation ID for this approved root: <installation-id>. This does not enable or install the target.
```

Copy `<installation-id>` for Steps 4 and 5.

Now enable `herdr-app` and run `sync`:

```bash
agent-marketplace adapter enable herdr-app
agent-marketplace sync
```

Expected output from `adapter enable`:

```text
Target herdr-app enabled in user config.
```

Expected output from `sync` includes:

```text
Place delivery: herdr-app: 1 changed path(s)
```

Notice that `sync` placed `mods/night-light/guide.md` under your Herdr App folder without running any upstream installer, recorded ownership under `$XDG_STATE_HOME/agent-marketplace`, and ran the profile's `initial-load` check.

## 4. Check drift and verify the installation

Confirm that the installation is in sync and run the profile's verification check on demand, replacing `<installation-id>` with the ID from Step 3:

```bash
agent-marketplace sync --check
agent-marketplace resource verify herdr-app.mod/night-light --installation "<installation-id>"
```

`sync --check` exits with status `0` without writing files. `resource verify` runs only the profile's approved check for the installed package and prints a one-line summary:

```text
Verified herdr-app/mod/night-light with check initial-load: pass (package sha256:..., profile sha256:..., generation ..., host version ... (verified), evidence target-verify).
```

If your local `herdr-app` version falls outside the profile's verified range or the check fails, `resource verify` reports `fail` and exits with status `1` without changing installed files.

## 5. Disable and retire the installation

Disable `herdr-app` first so a later `sync` does not reinstall the package:

```bash
agent-marketplace adapter disable herdr-app
```

Expected output:

```text
Target herdr-app disabled in user config.
```

Retire the recorded installation in a terminal:

```bash
agent-marketplace adapter retire "<installation-id>"
```

The command previews every file it will remove or cede and asks you to confirm:

```text
Retire installation <installation-id> for target herdr-app at "..." (state "...")?
Remove:
mods/night-light/guide.md
Cede:
(none)
Type yes to retire:
```

Type `yes` and press Enter. Expected output:

```text
Retired <installation-id>. Removed: mods/night-light/guide.md. Ceded: (none).
```

Notice that retirement removes only unchanged owned files and leaves unowned or edited files untouched. Clean up the temporary package directory and remove the `local-apps` entries from `~/.agents/config.yaml`:

```bash
rm -rf "$SOURCE"
```

## Next steps

Now that you have approved, deployed, verified, and retired a local resource package, you can:

- Deploy from a Git source, custom adapter, or hosted Marketplace: [How to approve and deploy an adapter](../how-to/approve-and-deploy-an-adapter.md)
- Understand how trust, ownership, aggregates, and verification fit together: [Adapters](../explanation/adapters.md)
- Look up every `adapter` and `resource` subcommand and flag: [Command line: `adapter`](../reference/cli.md#adapter) · [`resource`](../reference/cli.md#resource)
