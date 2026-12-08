## 1. Implementation

- [x] 1.1 Replace `Marketplace: %d limited` in `internal/tui/footer.go` with explicit shown-of-total copy (with a compact fallback for narrow widths).
- [x] 1.2 Surface truncated Marketplace discovery outcomes in `internal/tui/help.go` (`renderErrors`) and `hasDiagnostics()` as an informational/non-error section naming the endpoint, shown/total counts, and search-refinement hint.
- [x] 1.3 Ensure truncation never mutates drift status or error counts.

## 2. Verification

- [x] 2.1 Add spec-annotated Go tests in `internal/tui/footer_hints_test.go`, `internal/tui/discovery_test.go`, and `internal/tui/startup_browse_review_test.go`.
- [x] 2.2 Add or extend a real-terminal TUI QA journey under `tools/tui-qa/tests/` covering truncated Marketplace search display and `e` inspection, and update `tools/tui-qa/README.md`.
- [x] 2.3 Run `make validate`, `make spec-check`, and `make tui-qa`.
