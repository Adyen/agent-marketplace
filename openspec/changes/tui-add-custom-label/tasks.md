## 1. Implementation

- [ ] 1.1 Rename `install from source` hints and modal title copy to `add custom` / `Add custom source` across `internal/tui/keys.go`, `internal/tui/footer.go`, and `internal/tui/install_source.go`.
- [ ] 1.2 Add `actionInstallSource` (`Add custom source`, shortcut `i`) to `internal/tui/palette.go` and route it through `dispatchAction` in `internal/tui/app.go` with identical busy and invalid-config guards.
- [ ] 1.3 Update `site/docs/reference/tui.md` to match the updated label and palette entry.

## 2. Verification

- [ ] 2.1 Add spec-annotated Go tests in `internal/tui/palette_test.go`, `internal/tui/footer_hints_test.go`, and `internal/tui/install_source_test.go`.
- [ ] 2.2 Update/extend a real-terminal TUI QA journey under `tools/tui-qa/tests/` proving the new label and palette launch flow, and update `tools/tui-qa/README.md`.
- [ ] 2.3 Run `make validate`, `make spec-check`, and `make tui-qa`.
