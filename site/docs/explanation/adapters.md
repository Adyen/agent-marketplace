# Adapters

Adapters let `agent-marketplace` install resources for desktop apps and tools that do not fit harness compilation. Instead of translating a skill or hook into a coding-agent format, an adapter declares where an application stores its extensions, which files or shared JSON containers a resource may touch, and how to check or register what was installed.

## Why adapters exist

Coding harnesses share a common set of resource concepts: skills, commands, subagents, hooks, and MCP servers. `agent-marketplace` can compile those resources once and write native files for each harness.

Other tools have their own extension formats. A desktop terminal or workspace app might load JavaScript mods, JSON shortcut maps, themes, or plugins managed by its own CLI. Translating those resources through a compiler would lose meaning or break the app. Adapters solve this by separating two concerns:

- **Adapter definition:** describes one application's allowed roots, resource kinds, shared JSON files, shipped built-in names, and optional host commands.
- **Resource content:** supplies exact payload bytes and explicit destination mappings that match the adapter.

## Exact identity and interactive approval

Harness materialization writes only into well-known coding-agent directories. An adapter can point at another application's configuration directory and may declare host commands such as a version probe, an initial-load check, or register and unregister commands.

Because those paths and commands carry real trust boundaries, `agent-marketplace` binds every target to an exact profile identity: the target ID, its source, and the SHA-256 digest of the profile file. Before `sync` writes anything for a target, you approve that exact binding in a terminal with `agent-marketplace adapter trust`. Approval records:

- the operating system and exact profile digest;
- the canonical target directory and XDG state root;
- the declared command roles; and
- the canonical path and SHA-256 digest of the host executable when the profile declares commands.

Approval does not enable the target, install files, or run host commands. If the profile changes, the root moves, or the host executable's digest changes, the old receipt no longer matches and `sync` refuses to act until you approve the new binding. Organizations can grant exact preapprovals in `/etc/agent-marketplace/config.yaml` when machines follow a fixed layout.

## Delivery modes: place and register

An adapter resource kind declares one of two delivery modes.

### Place delivery

A `deliver: place` kind copies payload files directly into allowed subdirectories under the approved target root. It never invokes an upstream installer or rewrites payload bytes.

Every placed file is tracked in the durable ownership store under `$XDG_STATE_HOME/agent-marketplace`, keyed by the canonical target root and bound to the owning package and profile digest. Two rules protect your existing setup:

- **Fail closed on unmanaged files:** if a destination path already exists and is not owned by the package, `sync` refuses the package rather than overwriting or adopting the file. Even identical bytes on disk are not proof of ownership.
- **Preserve local edits:** if you edit or delete an owned file, `sync` reports drift and holds the package as a unit instead of silently clobbering your edits. Interactive retirement (`adapter retire`) removes only unchanged owned files and leaves edited or unowned files untouched.

### Shared aggregate files

Some applications store shortcuts or settings from several packages in one shared JSON file, such as `keys.json` or `programs.json`. An adapter can declare those files under `aggregates:` with an explicit allowlist of top-level containers and an `on_edit` policy:

- `cede`: if you edit or remove an owned entry, `agent-marketplace` keeps your bytes and stops re-adding that entry on future syncs.
- `restore`: if you edit or remove an owned entry, `sync` restores the package's declared value.

Unmanaged entries in the same JSON file always survive, and same-key collisions with unmanaged entries refuse without adoption.

### Register delivery

Some applications manage extensions through their own CLI inventory rather than scanning a directory. A `deliver: register` kind declares literal `inventory`, `register`, and `unregister` argv arrays with no shell interpolation. Placeholders (`{path}` and `{id}`) must appear as standalone arguments.

Before each command runs, `agent-marketplace` re-verifies the host executable's SHA-256 digest, journals the previous and desired state, and proves ownership only when durable records match live `(id, path)` inventory. Disabling a target never runs `unregister`; only safe deselection or explicit interactive retirement does.

## Direct sources and hosted Marketplaces

Adapter resources can come from three kinds of machine-scope sources:

- **Local directories:** read live with no acquisition lock. Useful while developing packages or testing changes on one machine.
- **Git repositories:** pinned to an exact commit in the v2 acquisition lock. `sync` reads profiles and packages only from that locked snapshot.
- **Hosted Marketplaces:** the Marketplace validates each curated package against an exact profile (configured via `adapter_assessments` or `host_resource_assessment_adapters`) and serves exact content-addressed revisions.

All three sources go through the same local approval, placement, aggregate ownership, verification, and retirement controls. Repository and personal-local configuration layers cannot select adapter resources because adapter roots are machine-wide.

## Native source discovery

Adapter resources usually ship as curated `resources/` packages. An adapter can instead declare `ingest` rules that recognize an application's native layout in place, so a repository of mods does not need a second curated copy. Discovery is strictly opt-in: a Git or directory source declares `source_adapter`, or a mirrored registry root selects `source_adapter` alongside its `adapter_assessments` binding.

The rules are declarative data. Discovery never runs a repository installer, a host command, or any adapter argv; it never modifies the source and cannot widen the kind's allowed destinations. Matched files flow through the same import validation as curated packages — package limits, shipped-name restrictions, aggregate fragment checks, and ownership rules all still apply — and every match produces the same resource name, content digest, and delivery mapping whether the input arrives through an exact Git snapshot, a local directory, or a hosted Marketplace mirror.

Failures close rather than guessing: a malformed rule, a symlink, a duplicate identity, conflicting file or aggregate ownership, or a missing declared file refuses with a path-specific diagnostic and installs or publishes nothing partial. A refused Marketplace refresh keeps the previous catalog; a refused `sync` leaves existing files and ownership state untouched. Because adapter approval binds the exact profile digest, editing the adapter's ingest rules invalidates prior trust and requires a fresh approval before any new writes.

Upgrade every CLI and server that reads a shared configuration or adapter before adding `source_adapter` or `ingest`. Older strict readers reject fields they do not recognize. Existing sources need no migration. Discovery does not install resources: select the resources you want and approve the exact adapter revision. The built-in adapter digest changes when its rules change, even for curated selections.

## Placement is not runtime readiness

`agent-marketplace` separates placement, manual setup, prerequisites, and verification:

- **Placement** means the files and aggregate entries match the selected package revision on disk.
- **Manual setup** lists human steps declared by the package author, such as restarting the host app.
- **Verification** (`resource verify`) runs only the profile's declared check (such as an `initial-load` check) against an already-installed package and records the exact package digest, profile digest, host version status, and outcome.

Passing a check does not guarantee that a package behaves properly in every runtime scenario, and failing a check does not delete or repair installed files. `status` shows placement, drift, and verification separately so you can tell which layer needs attention.

## Related documentation

- Tutorial (consumers): [Deploy your first adapter resource](../tutorials/deploy-your-first-adapter-resource.md)
- Tutorial (authors): [Validate your first adapter resource](../tutorials/validate-your-first-adapter-resource.md)
- Tutorial (operators): [Serve your first adapter resource](../tutorials/serve-your-first-adapter-resource.md)
- How-to: [Approve and deploy an adapter](../how-to/approve-and-deploy-an-adapter.md)
- Reference: [Adapters reference](../reference/adapters.md)
- Reference: [Command line: `adapter`](../reference/cli.md#adapter) · [`resource`](../reference/cli.md#resource)
