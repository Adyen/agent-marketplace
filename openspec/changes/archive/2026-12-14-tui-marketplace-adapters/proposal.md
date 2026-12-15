# Change: TUI Marketplace adapter discovery, interactive toggle, and command palette actions

## Why

Adapters and adapter resources indexed in a Marketplace are currently hidden from TUI Marketplace startup browse and search, cannot be toggled interactively with `Space`, and have no Command Palette (`:`) actions or Help (`?`) documentation.

## What Changes

- Surface Marketplace `adapter` and `<adapter>/<kind>` resources in TUI Marketplace startup browse and search (building on `adapter-place-v1` search visibility).
- Support interactive `Space` toggle (install/remove) for adapter resources from Marketplace discovery and configured local/Git registries in user config, preserving Marketplace digest verification and finding consent.
- Add adapter actions to the TUI Command Palette (`:`) and document adapter behavior in Help (`?`).
- Keep `Adapters` as a pinned section under View Settings (`v`) regardless of Kind/Source grouping.

## Release note

Discover, search, and toggle Marketplace and registry adapter resources directly from the TUI, with adapter actions in the command palette and help.
