# Proposal: Curated Herdr App Target Delivery

## Why

Teams collaborating on Herdr plugins need a safe, repeatable way to export mods, layouts, and themes from repositories, publish them through a Marketplace, and sync them onto developer machines without running upstream installers or overwriting personal files. The generic place engine and local import dry-run exist, but Herdr still lacks a curated target profile, generic curation fixtures, local CLI and TUI visibility for manual setup and unmet prerequisites, and published-evidence presentation in the Marketplace web UI.

## What Changes

- Ship the built-in macOS and Linux `herdr-app` target profile for `herdr-app/mod`, `herdr-app/layout`, and `herdr-app/theme` packages on the existing place engine, using exact profile identity, shipped-name protection, destination containment, interactive approval, ownership, and recovery rules.
- Add generic, personal-name-free curation fixtures covering the four practical Herdr package archetypes (standalone mod with manual setup, layout bundle with bundled mod and declared support files, mod requiring a bundled helper, and theme with no host check), plus curation refusals for unresolved placeholders and missing dependencies.
- Extend CLI and TUI place status views to display placement, manual setup, unmet prerequisites, host version status, named verification scope/outcome, and runtime evidence separately, and probe host version consistently during explicit `target verify`.
- Extend Marketplace browse and resource detail views to show published host-package evidence only, never claiming local paths, local executable discovery, local verification, or functional readiness.
- Accept host-scoped prerequisite kinds (such as `herdr-app/mod`) declared in curation sidecar `metadata.requires` while keeping unmet requirements distinct from placement under existing prerequisite semantics.
- Add a real-terminal TUI QA journey proving target selection, approval, package status, and collision remediation for `herdr-app`.

## Capabilities

### New Capabilities
- `herdr-app-target`: Built-in macOS and Linux `herdr-app` target profile (`mod`, `layout`, `theme`), generic fixture curation rules, shipped-name and incomplete-package refusals, and separation of placement, setup, verification, and runtime evidence.

### Modified Capabilities
- `target-profile-place`: Distinct CLI and TUI reporting of placement, manual setup, unmet prerequisites, host version status, and verification outcome, plus consistent host-version probing in `target verify`.
- `marketplace-web-ui`: Published-evidence-only presentation for host target packages on Marketplace browse and detail pages.
- `resource-prerequisites`: Accepting host-scoped prerequisite kinds declared in curation sidecars while preserving existing advisory and expansion semantics.

## Non-Goals

- No Windows support, other host profiles, or owned-entry aggregate merging (`keys.json`, `programs.json`).
- No register delivery mode, upstream installer execution, placeholder substitution, code rewriting, or automatic adoption of unmanaged files.
- No inference of functional readiness from placement, empty manual setup, or an initial-load check.
- No local machine paths, local executable status, or local verification results in the Marketplace web UI.
- No release publication or merge to `main`.

## Release note

Add the built-in macOS and Linux `herdr-app` target profile so teams can curate, publish, and sync Herdr mods, layouts, and themes through Agent Marketplace with explicit approval, collision protection, and separate reporting for placement, verification, prerequisites, and manual setup.
