## 1. Implementation

- [ ] 1.1 Replace top-right `compositeToasts` overlay over the detail pane with a dedicated non-overlapping notification strip in `internal/tui/app.go` / `internal/tui/composition.go` that adjusts pane body height cleanly at all supported terminal sizes (50×12+).
- [ ] 1.2 Retain a bounded in-session activity/sync log in `internal/tui/state.go` recording recent notifications and per-resource `materialize.Report` outcomes (installed/updated, removed, warnings/errors).
- [ ] 1.3 Format concrete sync completion counts in `finishSyncReload` (`internal/tui/app.go`) and add the scrollable Activity / Sync Log modal bound to `N` and exposed in `internal/tui/palette.go` and `internal/tui/keys.go`.

## 2. Verification

- [ ] 2.1 Update and add spec-annotated Go tests in `internal/tui/progress_findings_test.go`, `internal/tui/progress_test.go`, `internal/tui/preview_selection_test.go`, and `internal/tui/palette_test.go`.
- [ ] 2.2 Add a real-terminal TUI QA journey under `tools/tui-qa/tests/` proving non-overlapping notification rendering, concrete sync summary counts, and opening/scrolling/closing the Activity Log modal, and update `tools/tui-qa/README.md`.
- [ ] 2.3 Run `make validate`, `make spec-check`, and `make tui-qa`.
