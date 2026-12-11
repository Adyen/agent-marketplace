# Change: Adapter sync resilience, fresh state-root bootstrap, and CLI completeness

## Why

User testing revealed that fresh machines fail `sync` with `target.approval.state-root-invalid` before `$XDG_STATE_HOME/agent-marketplace` exists, a single unowned file collision aborts an entire adapter's sync and hides clean sibling resources from the TUI, `adapter list` omits local-directory adapters, `list` hides adapter resources, and `status` prints stale `PLACE PACKAGES` headers, a 14-line per-resource dump, and a contradictory `DRIFT: In sync` summary when an adapter file has drifted.

## What Changes

- Bootstrap `$XDG_STATE_HOME/agent-marketplace` safely (or treat absent state dir as `pending-trust`) during `sync` while keeping symlink/permission containment fail-closed.
- Isolate per-resource unowned collisions during adapter sync so clean sibling resources still place and remain visible in the TUI while colliding paths remain refused untouched.
- Include local-directory and Git adapters in `agent-marketplace adapter list` and surface adapter resources in `agent-marketplace list`.
- Update `agent-marketplace status` and `sync` output to use `ADAPTER RESOURCES` / adapter delivery terminology, reflect adapter file drift in the `DRIFT` summary, and make per-resource evidence concise by default (with full detail behind `--verbose`/`--json`).

## Release note

Fix fresh-machine adapter sync bootstrap, isolate per-resource collisions so clean siblings still sync, include all configured adapters/resources in `adapter list` and `list`, and align `status` drift reporting and terminology.
