# How to approve and deploy an adapter

Deploy an adapter resource to an application directory the CLI manages by ownership record rather than by harness compilation. An adapter is selected by its exact identity. Marketplace resources are assessed against that adapter; resources selected directly from Git or a local directory use the same trust, placement, verification, ownership, and retirement controls without being treated as hosted Marketplace resources.

The CLI ships one built-in profile, `herdr-app` (target ID `herdr-app`, usable locally as `builtin:herdr-app`). Other profiles may come from a Marketplace that advertises the `adapter-place-v1` feature, or from a Git or local-directory source selected in a machine-scope v4 configuration.

## Prerequisites

- `agent-marketplace` on your `PATH`, on macOS or Linux.
- An existing v4 user configuration and a profile admitted by organization policy.
- The profile's canonical target directory must exist before approval.
- A configured source that serves the selected profile and package: a registered Marketplace endpoint, a locked Git source, or a local directory. See [how to install from a hosted Marketplace](./install-from-a-marketplace.md) to register an endpoint.

## 1. Select the profile and package

### Guided install from a hosted Marketplace

When the adapter and its package are hosted on a Marketplace that advertises `adapter-place-v1`, use guided install. In these examples, replace `team` with your Marketplace alias. Adapters and their scoped resources appear in ordinary search results:

```bash
agent-marketplace search --marketplace team
```

Then install the scoped resource in user scope, using the dot-form kind shown in the `KIND` column:

```bash
agent-marketplace install --scope user --marketplace team example-app.mod/sample
```

The command resolves and verifies the exact adapter and package, prints the adapter's permission summary (target directory, `May write:` paths, `May run:` host commands, selected resources), and asks you to type `yes` in a terminal when the adapter is not yet trusted for the current root. On success it writes the exact config and lock entries, enables only the requested adapter — your other chosen targets are kept — syncs, and prints `Installed sample user-wide`. No coding-agent harness is required.

Trust rules still apply: `--yes` or piped input never grants trust. Headless use works only for an already enabled adapter whose exact current binding is trusted, and declining the prompt leaves trust, configuration, locks, and installed files unchanged.

After a successful guided install, skip to [Verify an installation](#4-verify-an-installation).

### Manual selection

You can instead select the exact profile and package revisions in the user configuration yourself — the form to use for Git or local-directory sources and when you want to review the pins before syncing. Merge these entries into your existing `sources` and `resources` maps, replacing the illustrative registry, target, package, and digest values:

```yaml
sources:
  hosted: {marketplace: "https://marketplace.example.com"}
resources:
  hosted:
    include:
      - tools/adapter/example-app: {revision: "sha256:<profile-digest>"}
      - tools/example-app.mod/sample: {revision: "sha256:<package-digest>"}
```

The resource's structured kind is `example-app/mod`; use `example-app.mod` in the locator. Leave the adapter disabled for now and run `agent-marketplace sync` to write the exact acquisition lock and cache the adapter. This step does not download the resource archive.

You can also select adapter resources directly from a Git or local-directory source. A resource-only selection for `herdr-app` uses the built-in adapter:

Merge these entries into your existing `sources:` and `resources:` maps, preserve your existing `targets:` or `harnesses:` list and its other entries, and keep the selected place adapter disabled until approval.

```yaml
sources:
  local-apps:
    directory: /absolute/path/to/adapter-resources
resources:
  local-apps:
    include:
      - herdr-app.mod/night-light
```

For a profile supplied by the source, select both the profile and a package:

```yaml
sources:
  git-apps:
    git: https://git.example.com/team/adapter-resources.git
    ref: main
resources:
  git-apps:
    include:
      - adapter/example-app
      - example-app.mod/sample
```

The Git repository or local directory contains adapters at `adapters/<adapter-id>.yaml` and resources at `resources/<adapter-id>/<local-kind>/<name>/`. A Git selection is read from the exact commit recorded in the v2 acquisition lock; sync reads local-directory content live and does not create a source lock for it. A local adapter edit changes its identity and needs a new trust receipt. Keep these scoped selections in user or organization configuration; repository and personal-local layers cannot select adapters.

For Git selections, run `agent-marketplace sync` before approval to write the commit pin. The built-in `herdr-app` profile with a local-directory source stays live and does not require a lock.

## 2. Approve the target

```bash
agent-marketplace adapter trust example-app
```

The command prints the adapter's permission summary on standard error — adapter source and digest, canonical target directory, `May write:` paths, `May run:` host commands, and selected resource counts — and asks you to type `yes` in a terminal. `--yes` is refused. The recorded receipt names the future installation ID for that approved root; approval alone does not enable the target or install anything.

An organization can instead ship exact preapprovals in `adapter_pretrusts:` in the organization root. Preapproval matches only an exact canonical root and state root; a mismatch produces no receipt, and a changed root, alias, or `XDG_STATE_HOME` needs new approval — it never relocates an existing installation.

## 3. Enable the target and sync

```bash
agent-marketplace adapter enable example-app
agent-marketplace sync
```

`adapter enable` adds only the target ID to your user adapter list (`harnesses:` or `targets:`); it refuses targets that are not selected, unknown, or blocked by organization policy. `sync` then stages each package outside the target root, publishes files in dependency order, commits ownership, and runs the profile's approved initial-load check. When the profile declares shared aggregate files — the built-in `herdr-app` profile declares `keys.json` and `programs.json` — `sync` merges each package's proven-owned entries into them and preserves unmanaged entries and unkeyed lists; an edited or deleted owned entry follows the aggregate's `on_edit` policy (`cede` keeps your bytes and stops re-adding, `restore` puts the package's value back).

Headless `sync` skips a target that is still waiting for consent and continues other work; `sync --check` stays read-only and reports `target.place.out-of-sync`. Collections keep members for unusable targets and report each skip with its reason.

If a sync is interrupted, `status` and `sync --check` return `dependency.recovery-required` without replaying anything. Run a writing `agent-marketplace sync` to complete or stop at the journaled point; every stop names the journal and the path where it stopped.

## 4. Verify an installation

```bash
agent-marketplace resource verify example-app.mod/sample --installation "<installation-id>"
```

`resource verify` runs only the named approved check for an already-installed package and records the exact revisions, host-version status, and result. It installs, activates, and repairs nothing, and it refuses without running anything when the files have drifted. The installation ID is the one the approval binding reported; when the adapter has exactly one recorded installation you may omit `--installation`, and when several match the refusal lists the candidate IDs. `status` also reports recorded verification results. Edited or deleted package files are reported as drift, keep the whole installed projection, and block upgrades as a unit.

## 5. Disable or retire

```bash
agent-marketplace adapter disable example-app
```

`adapter disable` removes only the target ID from the list. The profile selection, approval receipt, installed files, and ownership records all remain, and a later `adapter enable` restores deployment.

To remove an installation entirely, retire it in a terminal — by installation ID, or by adapter ID when that adapter has a single active installation:

```bash
agent-marketplace adapter retire example-app
```

The command previews the recorded root, the files it will remove, and the files it will cede, then requires typing `yes`; `--yes` and non-terminal use are refused. Only unchanged owned files and unchanged proven-owned aggregate entries are removed — edited and unowned bytes stay byte-for-byte, and edited files and entries are reported as ceded. Selection, receipts, locks, and caches are untouched. If a recorded parent directory cannot be proven, retirement refuses without changing the installation. Disable the target first if you do not want a later sync to reinstall a still-selected package.

## Related documentation

- [Deploy your first adapter resource](../tutorials/deploy-your-first-adapter-resource.md)
- [How to install from a hosted Marketplace](./install-from-a-marketplace.md)
- [How to troubleshoot sync drift](./troubleshoot-sync-drift.md)
- [Explanation: Adapters](../explanation/adapters.md)
- [Reference: Adapters](../reference/adapters.md)
- [Reference: Command line](../reference/cli.md#adapter)
- [Reference: Configuration layers](../reference/configuration-layers.md)
