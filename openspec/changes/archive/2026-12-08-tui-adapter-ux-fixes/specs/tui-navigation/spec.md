## ADDED Requirements

### Requirement: Adapter rows preserve safety, accuracy, and searchability in the TUI

The TUI SHALL preserve configured adapter IDs when saving target harnesses from the harness modal, prevent unsupported `Space` toggling on adapter rows and `Adapters` sections, display accurate adapter/resource kinds and owned-file drift in the list and preview pane, include matched adapter rows in the search match count with accurate enabled/disabled/adapter/drift search text, and preserve leading indentation on wrapped list continuation lines.

#### Scenario: Harness modal preserves adapters and adapter rows report accurate kind, drift, search, and toggle guards

- **WHEN** a user views adapters and drifted adapter resources in the TUI, searches for adapter status or drift terms, presses `Space` on an adapter or adapter resource row, and saves a harness change in the Harness modal (`H`)
- **THEN** the preview pane SHALL show the adapter or resource kind (`adapter` or `<adapter>/<kind>`) without `space = toggle`, drifted resources SHALL display warning status and match `drift` queries, the search bar SHALL include matched adapter rows in its match count, `Space` SHALL toast without opening a broken toggle modal, wrapped list rows SHALL preserve indentation, and saving the Harness modal SHALL keep existing adapter IDs in config
