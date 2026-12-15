# marketplace-web-ui Specification Delta

## MODIFIED Requirements

### Requirement: Resource prerequisite presentation

When the latest resource detail response includes `requires`, the resource page SHALL show `Requires` and `Required by` in dedicated split panes in the top section above the detail tabs so relationships remain visible without scrolling past content or switching tabs. When a revision-by-digest response includes `requires`, the revision page SHALL show the `Requires` pane in the top section above the detail tabs and SHALL NOT show the `Required by` pane. Each pane SHALL show its count when known and bound long lists with internal scrolling while keeping pagination controls reachable. Each `Requires` entry SHALL show its kind and name and exactly one badge: `resolved` when the entry includes `resolved`, linking to that resource's latest page; `external` when `resolved` is absent and a `registry` hint is present; and `unresolved` otherwise. An empty `requires` array SHALL state that the resource declares no requirements. Registry-authored hint text SHALL render as plain text and MUST NOT produce markup or links. On the latest resource page, when `required_by` is present, the page SHALL show a `Required by` list linking each dependent to its latest resource page, and an empty array SHALL show "none"; when `requires` is present and `required_by` is absent, the page SHALL state that dependents are unknown because some revisions are not yet indexed. When `requires` is absent, neither section SHALL be shown and the top section SHALL keep only the identity and installation panes.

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

#### Scenario: Revision page shows Requires without Required by

- **WHEN** a user views a revision-by-digest page whose response includes `requires`
- **THEN** the `Requires` pane MUST appear in the top section above the detail tabs with its item count
- **AND** the `Required by` pane MUST NOT be shown

#### Scenario: Requires and required by appear in top split panes above tabs

- **WHEN** a user views a latest resource detail page that includes prerequisite data and switches detail tabs
- **THEN** the `Requires` and `Required by` panes MUST appear in the top split-pane section above the tab list with their item counts
- **AND** both panes MUST remain visible after switching away from the Content tab
