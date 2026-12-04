# Deploy your first target package

This tutorial selects a target-profile package from a local directory, deploys it through the normal place-target lifecycle, and verifies the installed generation. The package is not sent through harness compilation. The same package layout works in a Git source; Git is pinned to an exact commit by the v2 acquisition lock.

## Before you begin

You need:

- `agent-marketplace` on your `PATH`;
- an existing v4 user configuration at `~/.agents/config.yaml`;
- the target application's supported host executable on your `PATH`; and
- the Herdr App target directory. Create `~/.config/herdr-app` on macOS. On Linux, create `$XDG_CONFIG_HOME/herdr-app` when `XDG_CONFIG_HOME` is absolute, or `~/.config/herdr-app` otherwise.

The example uses the built-in `herdr-app` profile. A package for another target also needs that target's profile file and must select `target-profile/<target-id>`.
If the macOS default goes through a symlink, such as a symlinked `~/.config`, approval refuses it with `target.approval.root-alias`. Set `HERDR_APP_HOME` to the absolute, canonical path of the existing target directory instead. That path must be strictly below your canonical home or XDG config directory. If it is outside both, it cannot be approved. Keep `HERDR_APP_HOME` set for the remaining steps if you use it.

## 1. Create a package source

Create the package sidecar and payload:

```bash
SOURCE="$(pwd)/target-packages"
mkdir -p "$SOURCE/packages/herdr-app/mod/night-light/payload"
cat > "$SOURCE/packages/herdr-app/mod/night-light/agent-marketplace.yaml" <<'EOF'
target_id: herdr-app
kind: herdr-app/mod
name: night-light
files:
  - source_path: guide.md
    destination_path: mods/night-light/guide.md
EOF
cat > "$SOURCE/packages/herdr-app/mod/night-light/payload/guide.md" <<'EOF'
# Night light

The night-light package is installed by agent-marketplace.
EOF
```

The sidecar's `kind` uses the structured form `herdr-app/mod`. User-facing v4 locators use the display form `herdr-app.mod`.

## 2. Select the local package

Merge only these entries into the existing `sources:` and `resources:` maps in `~/.agents/config.yaml`. Keep the existing `targets:` or `harnesses:` list and its other entries. Leave `herdr-app` disabled until you approve it:

```yaml
sources:
  local-apps:
    directory: /absolute/path/to/target-packages
resources:
  local-apps:
    include:
      - herdr-app.mod/night-light
```

Replace the example directory with the absolute path printed by `printf '%s\n' "$SOURCE"`. Target-profile selections are machine-scope, so a user configuration must not use a repository-relative directory path.

Run sync once to validate the source and configuration:

```bash
agent-marketplace sync
```

This does not deploy the package while the target is disabled. Local directory sources are read live and have no Git acquisition lock. For Git, publish the same directory structure in a repository and configure `git` with a fixed `ref`; sync records the exact commit in the v2 acquisition lock and reads the package only from that snapshot.

## 3. Approve and enable the target

```bash
agent-marketplace target approve herdr-app
agent-marketplace target enable herdr-app
agent-marketplace sync
```

Approval displays the profile and canonical target-root binding and requires typing `yes` in a terminal. Copy the installation ID from that output. `sync` places only selected packages whose profile is approved, then records ownership and runs the profile's approved initial-load check. Existing unowned destination files are refused rather than overwritten.

For a non-built-in profile, put `profiles/example-app.yaml` in the same Git or directory source and add both `target-profile/example-app` and a package such as `example-app.mod/sample` to its resource group. Editing a local profile changes its identity and requires a new approval.

## 4. Check and verify

```bash
agent-marketplace sync --check
agent-marketplace target verify herdr-app.mod/night-light --installation "<installation-id>"
```

The check is read-only. Verification runs the selected profile check for the already-installed package; it does not install or repair files. If the local package payload changes, a later `sync` reads the live content and updates only files the ownership record still proves are managed.

To remove the installation, retire the recorded ID in a terminal:

```bash
agent-marketplace target retire "<installation-id>"
```

Retirement removes only unchanged owned files and preserves unowned or edited bytes. The selection and local source remain configured, so disable the target first if you do not want a later sync to install it again.

For the full lifecycle and hosted Marketplace example, see [How to approve and deploy a place target](../how-to/approve-and-deploy-a-place-target.md).
