# How to use a local registry

Use a folder on your computer as a [registry](../glossary.md#registry), for example while you write your own skills.

## Prerequisites

- A local folder containing resources in a supported harness layout.
- `agent-marketplace` on your `PATH`.

## 1. Add the local folder to a configuration file

Declare a `directory` source in `.agents/config.yaml`:

```yaml
apiVersion: agent-marketplace/v4
sources:
  local:
    directory: ./agent-resources
resources:
  local:
    include:
      - skill/local-review
```

In the repository files `.agents/config.yaml` and `.agents/config.local.yaml`, a relative path starts at the repository root, not at the `.agents` folder. Use `directory: .` for the repository itself, `directory: ./skills` for its `skills/` folder, or `directory: ./resources/skills` for a deeper folder. These paths keep working when a teammate clones the repository somewhere else.

In `~/.agents/config.yaml`, in the organization configuration, and in included fragments, a relative path starts at the folder that contains the file. A relative path, and any symlink along it, must stay inside that starting folder. Absolute paths such as `/home/me/agent-resources` are used exactly as written. The CLI does not expand `~`, so write the full path to a folder in your home directory. A `directory` source accepts `source_harness`, but not `ref` or `path`.

## 2. Sync

```bash
agent-marketplace sync
```

Sync reads the folder as it is at that moment. It prints the usual `Installed <n>  Removed <n>  Malformed <n>  Errors <n>` summary, plus a `→` line when it writes or removes output. Directory sources never appear in `.agents/lock.yaml`.

## 3. Verify the result

```bash
agent-marketplace status
```

In `SYNCED RESOURCES`, `REGISTRY` shows the resolved absolute folder path and `CACHE` shows `local`. Typical output (`/abs/repo` stands for your paths; column widths vary):

```text
SYNCED RESOURCES
KIND   NAME          HARNESS  SOURCE  VIA  TARGET                                      REGISTRY                          REF  CACHE
skill  local-review  claude   REPO    -    /abs/repo/agent-resources/skills/...        /abs/repo/agent-resources              local
```

## Share a project skill with Rovo Dev CLI

[Rovo Dev CLI](https://support.atlassian.com/rovo/docs/extend-rovo-dev-cli-with-agent-skills/) and Codex both discover project skills in `.agents/skills/`. The `codex` target writes to this shared folder. Rovo Dev has no separate target in Agent Marketplace.

For a new repository with `agent-resources/skills/local-review/SKILL.md`, use this `.agents/config.yaml`:

```yaml
apiVersion: agent-marketplace/v4
harnesses: [codex]
materialization:
  mode: file
sources:
  local:
    directory: ./agent-resources
resources:
  local:
    include: [skill/local-review]
```

Run `agent-marketplace sync --check` first. Expect a pending write under `.agents/skills` and exit code 1 until you sync. Review all pending changes before running `agent-marketplace sync`. The `codex` list here applies to repository selections. Machine-wide selections use the user or organization harness list.

Check that `.agents/skills/local-review/SKILL.md` exists. In Rovo Dev CLI, open `/skills` and check the location of `local-review`. A built-in or user skill with the same name takes precedence over the project copy.

## Boundaries

- `allowed_registries` does not apply to directory sources.

## Troubleshooting

- If sync reports `v4.directory-path` with `relative directory source must remain within its source base directory`, the relative path leaves the repository (or the folder of the declaring file). Use an absolute path, or move the resources inside that folder.
- If no resources are discovered, check that the folder uses a recognized harness layout, or set `source_harness` on the source.
