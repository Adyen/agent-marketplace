# Change: Support target-profile packages and profiles from Git and local-directory sources

## Why

Target-profile packages (such as `herdr-app.mod/night-light`) currently can only be deployed through a hosted Marketplace server with Marketplace assessment locks. Every other resource kind in Agent Marketplace (skills, commands, subagents, hooks, MCP servers) works uniformly across local directories, Git registries, and hosted Marketplaces. Requiring a hosted Marketplace breaks that design philosophy and prevents local authoring and solo use even with built-in profiles like `herdr-app`.

## What Changes

- Allow consumers to select and sync target-profile packages from plain Git registries and local-directory sources in v4 `config.yaml` without a hosted Marketplace server.
- Allow built-in profiles (such as `herdr-app`) and Git/local target profiles to be approved (`target approve`), enabled (`target enable`), synced (`sync`), verified (`target verify`), and retired (`target retire`) using the same lifecycle as hosted profiles.
- Preserve all safety guarantees: interactive root approval, `fsboundary` containment, unowned collision refusal, durable ownership tracking, and exact Git lockfile pinning.

## Release note

Select target-profile packages from Git registries and local directories without a hosted Marketplace. Git sources pin an exact commit, and placement still requires approval of the target root.

## Capabilities

### Modified Capabilities

- `target-profile-place`: Support selecting, approving, enabling, syncing, verifying, and retiring target-profile packages and profiles from Git registries, local directories, and built-in profiles alongside hosted Marketplaces.

## Impact

- `internal/config/`, `internal/catalog/`, `internal/resolver/`, `internal/pipeline/`, `internal/lockfile/`
- `cmd/agent-marketplace/target.go`, `cmd/agent-marketplace/sync.go`
- `site/docs/how-to/approve-and-deploy-a-place-target.md`, `site/docs/tutorials/validate-your-first-target-package.md`, `site/docs/reference/cli.md`
