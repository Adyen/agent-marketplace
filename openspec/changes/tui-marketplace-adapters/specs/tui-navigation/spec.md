## ADDED Requirements

### Requirement: TUI Marketplace discovery and interactive toggle for adapter resources

The TUI SHALL surface Marketplace `adapter` and `<adapter>/<kind>` resources in startup browse and search results, allow interactive `Space` install and removal of adapter resources in user config with full Marketplace verification and security-finding consent, expose adapter actions in the command palette and help, and keep `Adapters` pinned under View Settings grouping changes. Interactive `adapter trust` and `adapter retire` SHALL remain CLI-only.

#### Scenario: Browse, search, and toggle a Marketplace adapter resource from the TUI

- **WHEN** a user opens the TUI against a Marketplace serving `adapter` and `<adapter>/<kind>` resources, searches for an adapter resource, toggles it with `Space`, and opens the command palette (`:`) and help (`?`)
- **THEN** the adapter and resource SHALL appear in `Available` and search results, `Space` SHALL update user config and lock after any required finding consent without auto-trusting an untrusted adapter, palette and help SHALL list adapter actions, and View Settings grouping changes SHALL keep `Adapters` pinned
