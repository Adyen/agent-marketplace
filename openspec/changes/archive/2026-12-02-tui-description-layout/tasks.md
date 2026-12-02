## 1. Implementation

- [x] 1.1 Add the `d` binding, command palette action, footer hint, and persisted description layout with backward-compatible defaults.
- [x] 1.2 Render the stacked list, separator, and summary using geometry shared by navigation and text selection.
- [x] 1.3 Show only Kind, Name, and Status fields in the stacked summary, preserve supplementary text and full detail fields, and place key hints beside fields with a narrow-pane fallback.
- [x] 1.4 Update the TUI product contract and layout-neutral existing specification wording.

## 2. Scenario Proof and Verification

- [x] 2.1 Bind "Toggle between summary layouts" to `TestDescriptionLayoutToggleMovesSummaryAndPersists` and the extended `tools/tui-qa/tests/preview-selection.spec.ts` journey; cover the palette action with `TestDescriptionLayoutIsAvailableInCommandPalette`.
- [x] 2.2 Bind "Stacked summary lists only kind, name, and status" to `TestStackedSummaryListsOnlyKindNameAndStatus` and the same real-terminal journey.
- [x] 2.3 Retain existing test bindings for digest abbreviation, distinct revisions, selection provenance, and unobscured notifications.
- [x] 2.4 Cover failed preference saves with `TestDescriptionLayoutSaveFailureKeepsLayoutAndPreservesFile` and backward compatibility with view-preference tests.
- [x] 2.5 Run the TUI Go tests, Go vet, CI lint, and all real-terminal TUI QA journeys; measure the render benchmarks. These checks passed before this artifact conversion, with 103 journeys and 5 helper tests passing.
- [x] 2.6 Validate the change with pinned strict OpenSpec validation and rerun `make spec-check` after archiving (87 items passed; 1845 scenarios bound; archive check passed).

## 3. Archive

- [x] 3.1 `openspec archive tui-description-layout --yes`
