# Tasks

- [x] Preserve existing non-harness adapter entries when saving from the TUI Harness modal (`internal/config/editor_add.go`, `internal/tui/harness.go`).
- [x] Add `RowTogglePlaceManaged` and guard `Space` on adapter/resource rows and `place:*` section headers (`internal/session/resource_actions.go`, `internal/tui/app.go`).
- [x] Fix `Row.KindLabel()`, `Row.Status()`, and preview pane fields for adapter and adapter-resource rows (`internal/session/rows.go`, `internal/tui/detail.go`).
- [x] Surface drift and fix `placeRowSearchText`, search match count, and wrapped row indentation (`internal/tui/place_view.go`, `internal/tui/flatitems.go`, `internal/tui/app.go`, `internal/tui/list.go`).
- [x] Add unit tests and update real-terminal TUI QA journey (`tools/tui-qa/tests/herdr-app-place.spec.ts`).
