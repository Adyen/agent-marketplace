## ADDED Requirements

### Requirement: Switchable resource summary layouts

The resource list SHALL support a side-by-side layout with the selected resource summary to the right, and a stacked layout with the list in the upper half and the summary below it, separated by a full-width horizontal rule. The stacked summary SHALL list only the resource kind, name, and status fields, with its key hints in a right-hand column beside them when the pane is wide enough. Pressing `d` SHALL switch between these layouts, and the command palette SHALL expose the same action. The selected layout SHALL be saved in the user TUI preferences; existing preference files without a layout SHALL continue to use side-by-side.

#### Scenario: Toggle between summary layouts

- **WHEN** a user presses `d` while viewing the resource list
- **THEN** the selected resource summary MUST move between the right side and the lower half without changing the selected resource
- **AND** the stacked layout MUST draw a horizontal separator between the list and the summary
- **AND** the chosen layout MUST be restored when the TUI starts again

#### Scenario: Stacked summary lists only kind, name, and status

- **WHEN** the stacked layout shows the selected resource summary
- **THEN** its field list MUST contain only `Kind:`, `Name:`, and `Status:`
- **AND** the description, collection summary, and malformed-resource error MUST still appear below the fields
- **AND** when the pane is wide enough, `space - Toggle` (for toggleable resources) and `enter - Full View` MUST appear right-aligned beside the last field rows instead of in a hint line below; otherwise the hint line MUST stay below
- **AND** the side-by-side summary and the full detail view MUST keep every field

## MODIFIED Requirements

### Requirement: Abbreviated digests in the TUI detail summary pane

The side-by-side TUI detail summary pane SHALL abbreviate 64-hex SHA-256 digests (`sha256:<64 hex>`) to `sha256:<first 12 hex>…` while keeping short non-digest revisions and non-SHA-256 or malformed values intact. When a Marketplace row's `Revision` equals its `Digest`, the summary pane SHALL omit the duplicate `Revision:` line. The full detail view (`enter`) SHALL retain the complete digest, and verification SHALL remain exact.

#### Scenario: Summary pane abbreviates SHA-256 digests and deduplicates identical revision

- **WHEN** the user selects a Marketplace discovery row in side-by-side layout whose `Revision` and `ContentDigest` are the same 64-hex `sha256:` digest
- **THEN** the summary pane MUST show a single abbreviated `Digest:` line with the algorithm and first 12 hex characters followed by `…` and MUST NOT repeat an identical `Revision:` line
- **AND** pressing `enter` to open full detail MUST still display the complete unabbreviated digest

#### Scenario: Distinct non-digest revision stays visible

- **WHEN** a Marketplace row in side-by-side layout has a human-readable revision such as `v1.2.0` distinct from its `sha256:` content digest
- **THEN** the summary pane MUST display `Revision: v1.2.0` alongside the abbreviated `Digest:` line

### Requirement: Selection layer and collection provenance in the detail pane

The side-by-side TUI detail summary pane SHALL display a `Source layer:` field describing which configuration layer(s) selected the resource (`organization default (optional)`, `organization (required)`, `user`, `project`, or `local`), and SHALL display an `Included via:` field listing the collection name(s) whenever the resource was pulled in through a collection revision or Git collection.

#### Scenario: Optional organization default and collection-selected resource show provenance

- **WHEN** the user selects an optional organization default resource and then a resource pulled in by a collection in side-by-side layout
- **THEN** the optional organization resource MUST show badge `O` in the list and `Source layer: organization default (optional)` in the detail pane
- **AND** the collection-selected resource MUST show `Included via:` naming its parent collection in the detail pane

### Requirement: Notifications never obscure detail-pane text or modals

Live TUI notifications SHALL render inside a dedicated non-overlapping notification strip rather than being stamped over detail-pane text or open modals. The strip SHALL remain bounded to at most three live notifications, expire entries independently, sanitize terminal control bytes, and preserve required list, detail, modal, and footer controls at 50×12, 80×24, and 120×34.

#### Scenario: Live notifications do not cover detail-pane content

- **WHEN** one to three notifications are active while viewing the list in either summary layout at 80×24 or 120×34
- **THEN** every line of the detail pane and footer MUST remain unobscured by notification text
- **AND** notifications MUST remain bounded to three entries and disappear when their timers expire
