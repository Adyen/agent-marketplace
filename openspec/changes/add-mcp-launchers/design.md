## Context

Harness entries come from resolved resources, and `sync`, `sync --check`, `status`, `list`, `remove`, `deinit` and `doctor --repair` all resolve through the same path. Rewriting files after a sync would show up as drift in every one of them.

## Goals / Non-Goals

Give an administrator one place to choose the executable for an origin. Do not add a second registry, change selections, or launch plugin members.

## Decisions

- Project once, after resolution, on standalone servers and collection leaves. The projection builds a new stdio server and never edits the shared resource, because catalog entries are reused.
- Match on the parsed origin, not a string prefix, so `https://host.example.evil` cannot match `https://host.example`.
- Build the entry from named fields only. Copying unknown fields would keep `type: http` next to `command`, which Factory Droid reads as an HTTP server without a URL.
- Pass header names and variable names as `--header-env <Header>=<VAR>`, and forward each variable under its own name, because Codex can only forward same-name variables.
- Sort headers by lowercase name. Header maps have no order, and unstable arguments would be reported as drift.
- Refuse the key by presence outside the organization layer, so an empty list cannot look accepted.
- Keep an unsupported server remote with a warning, rather than dropping authentication or transport settings.

## Risks / Trade-offs

- The command replaces the server's own authentication. Only the organization layer can choose it.
- Some clients print arguments when they list servers. URLs with user information, a query, a fragment or interpolation are therefore not projected, and header values never reach arguments.
- A fragment that two include branches load declares its origins twice and is refused.
