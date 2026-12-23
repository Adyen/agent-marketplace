# Design: Add `target list` and `target show` commands for loaded target profiles

## Context

All existing target commands sit directly under `agent-marketplace target` (`approve`, `disable`, `dry-run`, `enable`, `retire`, `verify`). Users need a read-only way to see what profiles exist (starting with `builtin:herdr-app`) and inspect their rules.

## Decisions

- **Subcommand layout:** Add `target list [--json]` and `target show <target-id> [--json]` directly under `agent-marketplace target`.
- **Sources included:** Always include built-in profiles (such as `herdr-app`) alongside any profiles selected and cached in the effective user/organization configuration, reporting approval/enablement status from local state without fetching or mutating anything.
- **Output format:** Human-readable table/detail text by default, indented JSON with `--json`.
