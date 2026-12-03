## MODIFIED Requirements

### Requirement: Versioned per-user view preferences

The TUI SHALL read view settings once at startup from `$XDG_STATE_HOME/agent-marketplace/tui.json`, falling back to `~/.local/state/agent-marketplace/tui.json`. Version 1 SHALL store `view.groupBy` and `view.thenBy`, with Status and None defaults, and the description layout specified by `tui-rendering`. Fold state SHALL remain session-only. Only confirmation of changed grouping or layout settings SHALL write this file, using atomic replacement. Preference loading and saving SHALL NOT access authored configuration or acquisition locks. A missing file SHALL use defaults silently. An unreadable, malformed, unsupported-version, invalid-axis, or invalid-layout file SHALL use defaults with one footer warning and SHALL remain untouched until the user confirms changed settings. Before saving, the TUI SHALL refresh valid readable preferences from disk and preserve the other saved preference. If the file is missing or readable but invalid, an explicit change SHALL save the other confirmed session setting, never an unconfirmed grouping preview. If the existing file cannot be read, the TUI SHALL refuse the save without replacing it. A read or save failure SHALL leave the requested change active for the session, show a save warning, and preserve the previous file without failing the TUI. Restart SHALL load the last successfully saved preferences, subject to the startup fallback rules.

#### Scenario: Confirmed preferences survive restart without config writes

- **WHEN** a user confirms changed grouping settings and restarts with an XDG state root or the home-directory fallback
- **THEN** the versioned preference file SHALL load the saved grouping, folds SHALL not persist, and authored config and acquisition locks SHALL remain untouched

#### Scenario: Missing invalid unreadable and failed-save preference files

- **WHEN** the preference file is missing, malformed, unsupported, invalid, or unreadable, the user cancels or accepts unchanged preferences, or an atomic save fails
- **THEN** startup SHALL continue with defaults and a warning only for a bad existing file, cancellation and unchanged acceptance SHALL write nothing, and failure SHALL leave existing bytes unchanged with visible feedback

#### Scenario: Confirmed preference saves handle unreadable and invalid files

- **WHEN** a user confirms a changed grouping or description layout while the existing preference file cannot be read
- **THEN** the change SHALL remain active for this session with a visible save warning, and the existing file bytes SHALL remain unchanged
- **AND** once the file is readable again, a subsequent explicit change SHALL be able to save
- **AND** when an explicit change repairs missing or readable invalid preferences, the other setting SHALL come from confirmed session state, not a grouping preview
- **AND** when independently loaded TUI windows save sequentially to a valid readable file, each save SHALL preserve the other preference most recently saved to disk
