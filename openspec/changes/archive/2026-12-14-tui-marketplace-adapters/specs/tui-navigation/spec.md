## ADDED Requirements

### Requirement: TUI Marketplace discovery and interactive toggle for adapter resources

The TUI SHALL surface Marketplace `adapter` and `<adapter>/<kind>` resources in startup browse and search results, allow interactive `Space` install and removal of adapter resources in user config with full Marketplace verification and security-finding consent, expose adapter actions in the command palette and help, and keep `Adapters` pinned under View Settings grouping changes. Interactive `adapter trust` and `adapter retire` SHALL remain CLI-only.

#### Scenario: Browse, search, and toggle a Marketplace adapter resource from the TUI

- **WHEN** a user opens the TUI against a Marketplace serving `adapter` and `<adapter>/<kind>` resources, searches for an adapter resource, toggles it with `Space`, and opens the command palette (`:`) and help (`?`)
- **THEN** the adapter and resource SHALL appear in `Available` and search results, `Space` SHALL update user config and lock after any required finding consent without auto-trusting an untrusted adapter, palette and help SHALL list adapter actions, and View Settings grouping changes SHALL keep `Adapters` pinned

## MODIFIED Requirements

### Requirement: Adapter rows preserve safety, accuracy, and searchability in the TUI

The TUI SHALL preserve configured adapter IDs when saving target harnesses from the harness modal, prevent unsupported `Space` toggling on adapter profile and status rows and `Adapters` section headers, allow eligible individual adapter resources to toggle subject to the verification and consent rules for adapter resources, display accurate adapter/resource kinds and owned-file drift in the list and preview pane, include matched adapter rows in the search match count with accurate enabled/disabled/adapter/drift search text, and preserve leading indentation on wrapped list continuation lines.

#### Scenario: Harness modal preserves adapters and adapter rows report accurate kind, drift, search, and toggle guards

- **WHEN** a user views adapters and drifted adapter resources in the TUI, searches for adapter status or drift terms, presses `Space` on an adapter profile or status row or an `Adapters` section header, and saves a harness change in the Harness modal (`H`)
- **THEN** the preview pane SHALL show the adapter or resource kind (`adapter` or `<adapter>/<kind>`) and advertise `space = toggle` only on eligible individual adapter resources, drifted resources SHALL display warning status and match `drift` queries, the search bar SHALL include matched adapter rows in its match count, `Space` on the guarded rows and section headers SHALL toast without opening a toggle modal, wrapped list rows SHALL preserve indentation, and saving the Harness modal SHALL keep existing adapter IDs in config
