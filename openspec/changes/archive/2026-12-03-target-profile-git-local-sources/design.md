# Design: Support target-profile packages and profiles from Git and local-directory sources

## Context

Today, `sync` only delivers place packages from Marketplace locks (`MarketplaceResourceLock`), and `target approve`/`target enable` require a locked Marketplace profile entry. Meanwhile, `builtin:herdr-app` is already compiled into the CLI, and Git/local registries are first-class sources for every other resource kind.

## Decisions

- **Unified source support:** Discover curated target-profile packages (`packages/<target-id>/<local-kind>/<name>/` with `agent-marketplace.yaml` + `payload/`) and target profile YAML files from local-directory and Git registry sources, using the same v4 `sources:` and `resources:` selection syntax (with `<target-id>.<local-kind>/<name>`).
- **Built-in profile selection:** When a consumer selects packages for a built-in target (such as `herdr-app`) from a Git or local source without an external profile override, resolve against the built-in profile identity (`builtin:agent-marketplace`) so `target approve herdr-app`, `target enable herdr-app`, and `sync` work with zero Marketplace infrastructure.
- **Locking:** Git sources pin exact commits in `lock.yaml` v2. For direct target-profile selections, verify the configured root against the pinned commit and validate the profile and package bytes read from that snapshot. A target-profile-only selection does not require a separate normalized source-revision manifest. Normalized source-revision manifests for ordinary harness roots and the v2 format remain unchanged. Local-directory sources remain live and unlocked.
- **Placement safety:** Interactive approval, `allowed_bases` / `fsboundary` containment, unowned collision refusal, and durable ownership records apply identically across all source types.
