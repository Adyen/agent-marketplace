## ADDED Requirements

### Requirement: Concrete sync summary and inspectable activity log modal

After synchronization completes authoritatively, the TUI SHALL report concrete installed/updated, removed, and warning counts from the materialization report and append the sanitized sync summary and recent notifications to a bounded in-session log. Pressing `N` or selecting the activity-log action in the `:` palette SHALL open a scrollable framed modal showing that log, closable with `esc` or `N`.

#### Scenario: Sync reports change counts and records them in the activity log modal

- **WHEN** synchronization installs and removes resources and settles cleanly
- **THEN** the completion notification MUST report the concrete installed and removed counts
- **AND** opening the Activity / Sync Log modal via `N` or the command palette MUST display those recorded resource changes and close cleanly on `esc`
