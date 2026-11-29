## 1. Implementation

- [ ] 1.1 Update `renderMarketplaceConsent` and `resizeMarketplaceConsentViewport` in `internal/tui/discovery.go` and `viewContent` in `internal/tui/app.go` to render inside `modalFrame` composed over the base screen, with the finding-count header and explicit `[Y] Install` / `[N] Cancel` modal controls.
- [ ] 1.2 Ensure wheel scrolling, `j`/`k`/`pgup`/`pgdn`/`g`/`G`, `y`/`n`/`esc`, and `Ctrl+C` continue to work identically at 50×12, 80×24, and 120×34.

## 2. Verification

- [ ] 2.1 Add spec-annotated Go tests in `internal/tui/discovery_test.go`, `internal/tui/modal_frame_test.go`, and `internal/tui/terminal_size_contract_test.go`.
- [ ] 2.2 Add or extend a real-terminal TUI QA journey under `tools/tui-qa/tests/` proving the framed consent modal, scroll, cancel, and confirm flows, and update `tools/tui-qa/README.md`.
- [ ] 2.3 Run `make validate`, `make spec-check`, and `make tui-qa`.
