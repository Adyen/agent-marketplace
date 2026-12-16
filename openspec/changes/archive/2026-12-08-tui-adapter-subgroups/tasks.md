## 1. Implementation
- [x] Group adapter rows by adapter ID in `internal/tui/place_view.go` and emit foldable depth-1 adapter subgroup sections under `Adapters` in `internal/tui/flatitems.go`.

## 2. Verification
- [x] Add unit tests in `internal/tui/place_view_test.go` proving per-adapter subgrouping, independent folding, top-level folding, and search filtering with fold-state restoration.
- [x] Extend `tools/tui-qa/tests/herdr-app-place.spec.ts` and update `tools/tui-qa/README.md` to verify per-adapter subgrouping, folding, and search in a real terminal.
- [x] Run `make spec-check`, `herdr-app-place` TUI QA journey, and `internal/tui` tests, then archive the change.
