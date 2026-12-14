# marketplace-web-ui Specification Delta

## REMOVED Requirements

### Requirement: Resource prerequisite presentation

**Reason**: Revision-by-digest pages now display both `Requires` and `Required by` split panes rather than omitting `Required by`.

**Migration**: Replaced by "Resource and revision prerequisite presentation".

## ADDED Requirements

### Requirement: Resource and revision prerequisite presentation

When a latest resource or revision-by-digest response includes `requires`, the page SHALL show `Requires` and `Required by` in top split panes above the detail tabs with known counts and bounded scrollable lists. `Requires` entries SHALL show kind, name, plain-text hints, and one badge (`resolved` linking to the resource, `external`, or `unresolved`). `Required by` SHALL list linked dependents, "none" when empty, or unknown when absent. When `requires` is absent, neither pane SHALL appear.

#### Scenario: Requires entries carry one badge each

- **WHEN** the latest resource detail response has prerequisites that are resolved, unresolved with a registry hint, and unresolved without a hint
- **THEN** the Requires list MUST show them in response order with the `resolved`, `external`, and `unresolved` badges respectively
- **AND** only the resolved entry MUST link to a resource page

#### Scenario: Hint text renders as plain text

- **WHEN** a prerequisite's registry or path hint contains markup
- **THEN** the page MUST render it as literal text without creating elements or links

#### Scenario: Required by shows dependents, none, or unknown

- **WHEN** the latest resource detail response has a non-empty `required_by`, an empty `required_by`, or `requires` without `required_by`
- **THEN** the page MUST link each dependent, show "none", or state that dependents are unknown, respectively

#### Scenario: Absent prerequisite data shows no sections

- **WHEN** the response has no `requires`
- **THEN** neither the Requires nor the Required by section MUST be shown

#### Scenario: Revision page shows Requires and Required by

- **WHEN** a user views a revision-by-digest page whose response includes `requires` and `required_by`
- **THEN** the `Requires` and `Required by` panes MUST appear in the top split-pane section above the detail tabs with their item counts

#### Scenario: Requires and required by appear in top split panes above tabs

- **WHEN** a user views a latest resource detail page that includes prerequisite data and switches detail tabs
- **THEN** the `Requires` and `Required by` panes MUST appear in the top split-pane section above the tab list with their item counts
- **AND** both panes MUST remain visible after switching away from the Content tab
