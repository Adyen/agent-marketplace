## Why

When a Marketplace resource installation carries security findings, `paneMarketplaceConsent` switches to an unframed full-screen view whose header only says `"Verified Marketplace install / Install this exact verified revision?"` while hiding the `y install · n/esc cancel` confirmation keys in a cramped single-line footer at the bottom of the screen. Users find the prompt confusing and easily miss how to confirm or cancel.

## What Changes

- Render Marketplace risk consent inside a consistent bordered modal frame (`modalFrame`) overlaid on the TUI, matching the visual grammar of other confirmation dialogs.
- Lead the modal header/summary with the exact finding count and reason (for example `"2 security findings require confirmation before installing"`), above the scrollable findings preview viewport.
- Place prominent confirmation controls (`[Y] Install` and `[N] Cancel`, plus scroll/Esc hints) directly inside the modal footer/action area while preserving `y`/`n`/`esc`, keyboard/wheel scrolling, Ctrl+C hard quit, and bounded 50×12 rendering.

## Capabilities

### Modified Capabilities

- `tui-rendering`: framed Marketplace risk-consent modal with clear finding summary and in-modal confirmation controls.
- `tui-interactions`: preserve consent keyboard/scroll routing and fail-closed cancellation inside the framed modal.

## Impact

`internal/tui/discovery.go`, `internal/tui/app.go`, `internal/tui/modal_frame.go`, consent unit tests, and `tools/tui-qa/tests/`. No change to which plans require risk acceptance (`RequiresRiskAcceptance()`).

## Release note

Redesigned the TUI Marketplace security-findings confirmation screen into a framed modal with a clear finding summary and prominent Install/Cancel controls.
