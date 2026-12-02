## ADDED Requirements

### Requirement: Resource list prerequisite markers

A Resource list row whose `implied` flag is `true` SHALL display an inline `Req` badge beside the Resource name. A row whose `hasUnmetPrerequisites` flag is `true` SHALL display an inline `Unmet req` warning badge beside the Resource name. Preview-only rows and rows with no prerequisite relationship SHALL render without prerequisite badges.

#### Scenario: Implied and unmet rows display inline prerequisite badges

- **WHEN** the workspace list contains an expansion-selected implied Resource, a Resource with an unmet prerequisite, a preview-only Resource, and an unrelated Resource
- **THEN** the implied row MUST display the `Req` badge and the requiring row MUST display the `Unmet req` warning badge
- **AND** the preview-only and unrelated rows MUST display neither badge

### Requirement: Inspector prerequisite sections

When the selected Resource has `requires` entries, the Details inspector SHALL display a "Requires" section in declaration order with each entry's kind, name, one status badge (`met`, `implied`, `preview`, `excluded`, or `unmet`), and optional plain-text redacted hint. When it has `requiredBy` entries, it SHALL display a "Required by" section. Empty sections SHALL NOT render, and malformed declarations SHALL keep their Diagnostics warning.

#### Scenario: Inspector displays Requires and Required by sections

- **WHEN** a user selects a Resource with declared prerequisites and a Resource with dependents
- **THEN** the Details inspector MUST show the "Requires" section in declaration order with one status badge per entry and plain-text hints
- **AND** it MUST show the "Required by" section listing only prerequisite dependents
- **AND** an empty Requires or Required by section MUST NOT render, independently of the other section
- **AND** malformed declarations MUST keep their existing diagnostic

### Requirement: Inspector prerequisite navigation

In the Details inspector, any "Requires" or "Required by" entry carrying a `rowId` SHALL render as a keyboard-accessible control that selects, reveals, and scrolls to that target Resource in the workspace list. Any entry without a `rowId` SHALL render as non-interactive plain text.

#### Scenario: Clicking a prerequisite or dependent jumps to that Resource

- **WHEN** a user activates a "Requires" or "Required by" entry that carries a `rowId`, even while a filter or folded section hides the target row
- **THEN** the workspace MUST reveal, select, and scroll to that target Resource
- **AND** an unmet entry without a `rowId` MUST remain non-interactive plain text
