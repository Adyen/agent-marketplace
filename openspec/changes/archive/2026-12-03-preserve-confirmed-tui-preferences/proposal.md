## Why

Confirmed grouping and description-layout saves currently discard preference-load warnings and can replace the other saved setting with defaults. An unreadable existing file must not be overwritten merely because the user changes a view.

## What Changes

- Refuse preference saves when the existing file cannot be read, retaining the requested session change and showing a save warning.
- Preserve the other confirmed session setting when an explicit change repairs missing or invalid preferences, excluding unconfirmed grouping previews.
- Continue refreshing valid preferences from disk before each save so sequential changes from independently loaded windows preserve the other saved setting.
- Document failed-save/restart behavior and the layout palette action.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `tui-startup`: safe merging and repair of versioned per-user preferences.

## Impact

TUI preference loading/saving, regression tests, one real-terminal journey, and the published TUI reference. No authored config, acquisition-lock, or harness-output changes.

## Release note

Changing TUI grouping or description layout no longer overwrites unreadable preferences or resets the other confirmed setting when repairing an invalid file. If saving fails, the change remains active for the session and a warning explains that it was not saved.
