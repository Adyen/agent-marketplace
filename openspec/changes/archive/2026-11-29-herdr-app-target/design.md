# Design: Curated Herdr App Target Delivery

## Overview

This change adds the first concrete host profile (`herdr-app`) on top of the existing place engine (`internal/targetprofile`, `internal/pipeline`, `internal/ownership`, `pkg/marketplace`). Every security, containment, approval, ownership, and crash-recovery invariant comes from the existing place engine; no parallel delivery or ownership store is introduced.

## Built-in `herdr-app` Profile Shape

The curated `herdr-app` profile (`apiVersion: agent-marketplace.io/target-profile/v1`) declares:

- **Platforms:** `macos`, `linux`.
- **User root:** default `~/.config/herdr-app` on macOS and `${XDG_CONFIG_HOME}/herdr-app` on Linux, overrideable via `HERDR_APP_HOME`, constrained to `allowed_bases: [home, xdg-config]`.
- **Host executable and version probe:** `herdr-app`, probed via `herdr-app --version` with `(\d+\.\d+\.\d+)`, recording bounded verified range metadata without treating host documentation or a different version as verified.
- **Shipped names:** built-in Herdr mod and layout names declared under `host.shipped`, refused at ingestion and `target dry-run`.
- **Verification check:** `initial-load` (`scope: eager-package-load`, `argv: [check, "{subject}"]`, `subject: {under: mods, component: package-name}`) bound to `herdr-app/mod`.
- **Accepted local kinds:**
  - `mod`: `deliver: place`, `into: [mods/]`, `verify: initial-load`
  - `layout`: `deliver: place`, `into: [layouts/, mods/]`, explicit permitted `support_files`
  - `theme`: `deliver: place`, `into: [themes/]`, no `verify` rule (explicitly reported as `not-configured` / unverified)

## Generic Curation Fixtures (No Personal Names)

All tests, specs, and examples use generic, scrubbed archetypes modeled on real Herdr plugin shapes:

1. **`pane-switcher` (`herdr-app/mod`):** Native `mods/pane-switcher/` payload, display-only `README.md`, excluded upstream `install.sh`, and pending `manual_setup` entries for keybindings and kept-window activation.
2. **`link-opener` (`herdr-app/mod`):** Tests both refusal and curation repair. The raw form references an unbundled helper outside the selected payload and is refused; the curated form bundles the helper inside `mods/link-opener/`.
3. **`workspace-bundle` (`herdr-app/layout`):** Multi-file setup combining `layouts/workspace-bundle.json`, bundled `mods/review-queue/`, an explicitly permitted root support file (`review-prompt.md`), `metadata.requires` (`herdr-app/mod:pane-switcher`), and `manual_setup` notes for layout switching and deferred `keys.json` bindings.
4. **`queue-board` (`herdr-app/layout`):** Negative curation fixture with unresolved template placeholders and a missing external script; refused as an incomplete source rather than repaired via substitution or script execution.
5. **`midnight-theme` (`herdr-app/theme`):** Theme with no declared host check; placed cleanly and reported as `not-configured` / unverified.

## Local Status vs. Marketplace Evidence Separation

A live sandbox walkthrough on the current place engine surfaced two specific local reporting gaps that this change closes:

1. **CLI and TUI status visibility:** `agent-marketplace status` already renders `PLACE PACKAGES` with verification and drift, but does not yet surface package `manual_setup` items, unmet `metadata.requires` items, or separate runtime-evidence status. Both CLI and TUI will render these fields distinctly so users never mistake placement or a passing initial-load check for completed setup or exercised runtime readiness.
2. **Consistent host version probing in `target verify`:** `sync` records `passed (<version>, verified|unverified)`, whereas `target verify` currently records `host version unknown`. `target verify` will run the approved `version_probe` (when declared and approved) alongside the named check so recorded host version evidence stays consistent.
3. **Marketplace web UI:** Browse and detail views show only published evidence (profile revision, host version observations, named check scope/result if published, manual setup notes, prerequisites, and security findings). They never display or imply local paths, local executable discovery, local verification, or runtime readiness.

## Prerequisites Integration

Host-scoped kinds (`<target-id>/<local-kind>`, such as `herdr-app/mod`) are accepted in curation sidecar `metadata.requires` under the existing `resource-prerequisites` contract. Unmet prerequisites remain advisory by default (and follow `requires.expand` when enabled), and are always displayed separately from placement and manual setup.

## Risks and Trade-offs

- **Unresolved future Herdr shipped-file replacement behavior** remains documented as an explicit limitation, not a promised engine outcome.
- **Aggregate file merging (`keys.json`, `programs.json`)** stays deferred to the owned-entry aggregates phase; `keys.json` remains excluded from payload and reported in `manual_setup`.
- **Initial-load checks are not runtime tests:** A missing Python helper or unresolved placeholder can survive a host load check, so curation refusal remains required and UI copy never elevates a load check to runtime readiness.
