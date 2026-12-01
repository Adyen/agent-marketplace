## Why

The `i` shortcut is labeled `install from source` in the footer, key help, and modal, which reads like compiling software from source rather than adding a custom Git repository or local directory. It is also missing from the command palette (`:`), making it harder to discover.

## What Changes

- Rename the user-facing TUI label for `i` from `install from source` to `add custom` (with modal title `Add custom source` and clear prompt copy explaining Git URL, web URL, or local directory).
- Expose `Add custom source` (`i`) as an eligible action in the command palette (`:`) through the shared guarded dispatcher, honoring the same invalid-config and busy-operation guards as pressing `i`.
- Keep all existing `i` modal mechanics (Source → Pick → Review, allowlist validation, lock-pinned recovery, and CLI `install --from`) unchanged.

## Capabilities

### Modified Capabilities

- `tui-feedback`: expose `Add custom source` in the command palette and update footer/help copy.
- `tui-interactions`: clarify custom-source modal wording while keeping existing guards and steps.

## Impact

`internal/tui/keys.go`, `internal/tui/footer.go`, `internal/tui/palette.go`, `internal/tui/install_source.go`, `internal/tui/app.go`, unit tests, `site/docs/reference/tui.md`, and `tools/tui-qa/tests/`.

## Release note

Renamed the TUI `i` action from "install from source" to "add custom" and added it to the `:` command palette.
