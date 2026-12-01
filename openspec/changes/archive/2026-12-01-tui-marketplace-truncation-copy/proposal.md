## Why

When a free-text Marketplace search matches more than the 50-item discovery page limit, the TUI footer shows `Marketplace: 1 limited` in yellow with no explanation of what is limited, how many matches exist, or how to inspect or resolve it. Pressing `e` does not explain it either.

## What Changes

- Replace the opaque `Marketplace: N limited` footer segment with explicit match-count guidance (for example `showing 50 of 142 matches — refine search`, or a compact form when terminal width is tight).
- Record truncated discovery endpoints in the diagnostics/status view (`e`) with the endpoint display name, shown count, total match count, and remediation hint ("refine your search query to narrow results"), without classifying truncation as an error or changing drift/health state.
- Keep startup full-catalog pagination unchanged.

## Capabilities

### Modified Capabilities

- `tui-feedback`: explicit truncation copy and inspectable truncation details without altering snapshot health.

## Impact

`internal/tui/footer.go`, `internal/tui/help.go`, `internal/tui/discovery.go`, unit tests, and `tools/tui-qa/tests/`.

## Release note

Replaced the opaque "Marketplace: N limited" footer indicator with explicit match-count guidance and inspectable details in the status/diagnostics overlay.
