## MODIFIED Requirements

### Requirement: Right-hand text selection coexists with mouse scrolling

The TUI SHALL highlight unmodified left-button drags within the resource summary (beside or below the list) or right-hand file-preview pane and copy the selected displayed text on release through the terminal clipboard protocol. It SHALL preserve complete Unicode characters and exclude styling, terminal control sequences, neighboring panes, and layout padding from copied text. A click without a drag SHALL NOT copy. Selection SHALL NOT begin in the resource list, bundle tree, footer, or an overlay other than the errors body. Existing wheel routing and frame pacing SHALL remain unchanged. Scrolling, resize, resource or file changes, and replacement preview content SHALL clear stale selection. Out-of-pane drags that began inside a selectable pane SHALL be clipped to that pane. Escape SHALL clear selection before its normal action; Ctrl+C SHALL retain hard-exit behavior.

#### Scenario: Forward and backward drags copy displayed Unicode text

- **WHEN** the user drags forward or backward across one or multiple displayed lines in the resource summary (beside or below the list) or right-hand file-preview pane
- **THEN** the selected text MUST be visibly highlighted and copied on release with complete Unicode characters, without styling or terminal controls

#### Scenario: Gestures outside selectable text do not copy

- **WHEN** a drag starts in the resource list, bundle tree, footer, or an overlay other than the errors body, or the user clicks without dragging
- **THEN** the TUI MUST NOT select text or write to the clipboard

#### Scenario: Scrolling clears selection without changing navigation

- **WHEN** a vertical wheel event arrives while summary or file-preview text is selected
- **THEN** selection MUST clear and the existing pointer-targeted one-entry or one-line navigation MUST occur with resource-list frame pacing unchanged

#### Scenario: Selection remains safe across view changes and exits

- **WHEN** selection is active and the terminal resizes, the selected resource or file changes, preview content is replaced, the drag leaves its pane, Escape is pressed, or Ctrl+C is pressed
- **THEN** resize and content changes MUST clear stale selection, out-of-pane dragging MUST stay clipped to the selectable pane, Escape MUST clear selection before its normal action, and Ctrl+C MUST retain hard-exit behavior

#### Scenario: Terminal gestures deliver only the selected text

- **WHEN** the running TUI receives wheel navigation followed by an encoded summary drag and release in either layout
- **THEN** its terminal output MUST show the selected text highlight and emit a clipboard write containing exactly the selected displayed text
- **AND** ignored gestures MUST emit no clipboard write

### Requirement: Left clicks navigate the resource list and bundle tree

The TUI SHALL treat an unmodified left-button press and release in the same cell over the resource list, or over the tree of the split bundle browser, as a navigation click. A navigation click on an unselected resource row SHALL select it; on the already-selected resource it SHALL open that resource's details as Enter does; on a section header it SHALL select that header and fold or unfold it. A navigation click on a bundle-tree file SHALL select it and request its preview unless that file is already previewed, and on a directory SHALL select it and expand or collapse it. A press that moves to another cell, or is followed by a key or wheel event, before release, a click with a modifier or another button, and a click over the header, search row, footer, an empty list row, the resource summary, an overlay, a dialog, or the command palette, while a search is being typed, or below the minimum terminal size SHALL NOT perform a TUI action. A navigation click SHALL clear any summary or file-preview text selection and SHALL NOT write to the clipboard. Wheel routing, frame pacing, and summary and file-preview text selection SHALL remain unchanged.

#### Scenario: Clicking a resource row selects it

- **WHEN** the user clicks an unselected resource row, including a row that wraps, follows a scrolled list offset, or lies beyond the old side-by-side list boundary in stacked layout
- **THEN** that row MUST become the selected entry and the summary MUST show its details in the active layout
- **AND** the TUI MUST NOT write to the clipboard

#### Scenario: Clicking the selected resource opens its details

- **WHEN** the user clicks the resource row that is already selected
- **THEN** the TUI MUST open that resource's detail view as Enter does

#### Scenario: Clicking a section header toggles its fold

- **WHEN** the user clicks a section header in the resource list
- **THEN** that header MUST become the selected entry and its section MUST fold if expanded or unfold if folded

#### Scenario: Clicking a bundle-tree entry selects and previews it

- **WHEN** the user clicks a file or directory in the tree of the split bundle browser
- **THEN** a file MUST become the selected entry and its preview MUST be requested unless that file is already previewed
- **AND** a directory MUST become the selected entry and expand if collapsed or collapse if expanded

#### Scenario: Clicks that do not target a navigable row are ignored

- **WHEN** a press moves to another cell, or a key or wheel event arrives, before release, a click uses a modifier or a non-left button, or a click lands on the header, search row, footer, an empty list row, the resource summary, an overlay, a dialog, or the command palette, or arrives while a search is being typed or below the minimum terminal size
- **THEN** the selection, fold state, and active view MUST remain unchanged and the TUI MUST NOT write to the clipboard

#### Scenario: Terminal clicks navigate the running TUI

- **WHEN** the running TUI receives encoded left press and release input over a resource row, then over the same row again, after a drag that began in the resource list
- **THEN** the drag MUST leave the selection unchanged, the first click MUST show that resource's details, and the second click MUST open its detail view
- **AND** no click MUST emit a clipboard write
