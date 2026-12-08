# tui-rendering Specification

## Purpose
Defines accessible terminal rendering and lifecycle guarantees for the keyboard and mouse interface using the user's terminal color palette.

## Requirements

### Requirement: Bounded and safe rendering

The TUI SHALL fit its active view and modal within 50 columns by 12 rows. Sanitization of remote text, paths, diagnostics, errors, configuration values, and Markdown-derived text SHALL follow `session-rendering-safety`. Below the minimum size the TUI SHALL show only a resize-required view, suspend normal input, and allow q and Ctrl+C.

#### Scenario: Hostile input at minimum size

- **WHEN** an untrusted row name or diagnostic contains terminal control bytes and the terminal is 50×12
- **THEN** the control bytes render as visible escapes without changing terminal state or hiding required actions

#### Scenario: Undersized terminal

- **WHEN** the terminal shrinks below 50×12 during a modal
- **THEN** the resize-required view replaces the modal without accepting workflow input, and resizing back restores the prior workflow

### Requirement: Theme and composed views

The TUI SHALL use semantic status, accent, selection, muted and border roles mapped to the terminal's ANSI palette, retain distinguishable no-color status labels, and compose list, modal and notification views without hiding required keys or displacing selection. The TUI SHALL use the cell-motion mouse-reporting behavior defined by `tui-mouse-navigation` without enabling all-motion tracking.

#### Scenario: Colorless and narrow rendering

- **WHEN** the display has no color or is at the minimum supported dimensions
- **THEN** status remains readable and modal and quit controls remain within physical bounds

#### Scenario: Mouse reporting agrees with wheel navigation

- **WHEN** the normal TUI program enters the alternate screen
- **THEN** it MUST enable cell-motion mouse reporting for wheel navigation without enabling all-motion tracking

### Requirement: Terminal restoration
The TUI SHALL restore captured termios, disable bracketed paste, show the cursor, and leave the alternate screen on clean quit, handled signal, startup failure or returned error. Only the interrupt sentinel SHALL be treated as a clean interrupt; other errors SHALL preserve their identity and be escaped before printing.

#### Scenario: Error after entering alternate screen
- **WHEN** the interactive program returns an error while the alternate screen is active
- **THEN** terminal settings are restored and the original error remains detectable

### Requirement: Consistent modal frame
Every modal SHALL render in one frame whose width is bounded by the terminal, with a complete border, a title, one focus indicator per option, each accelerator shown once, and a single hint row. Paths that do not fit SHALL be shortened in the middle so their file name stays visible.

#### Scenario: Modal at common sizes
- **WHEN** any modal opens at 50×12, 80×24 or 120×34 with long configuration paths
- **THEN** every modal line fits the terminal, the border is complete, and the file names of shortened paths remain visible

### Requirement: Editor handoff screen
While an external config editor runs, the TUI SHALL show a screen on the alternate screen that names the file being edited, rather than the terminal contents from before the TUI started. After the editor exits the TUI SHALL leave that screen and resume. When the editor exits successfully the TUI SHALL reload the configuration without further input. When it exits with a failure the TUI SHALL report the failure with editor recovery guidance and SHALL NOT write the file itself; changes the editor saved before failing appear after the user reloads with `r`. Either way, later configuration writes in the same session SHALL be accepted.

#### Scenario: Editor running
- **WHEN** a user opens a config layer in an external editor
- **THEN** the terminal shows the waiting screen naming the file until the editor exits, and the pre-launch screen is not shown

#### Scenario: Editor exit reloads and frees writes
- **WHEN** the external editor saves a configuration change and exits, or exits with a failure
- **THEN** a successful exit MUST show the edited configuration without the user pressing reload, and a failed exit MUST be reported as an error with editor recovery guidance without the TUI writing the file
- **AND** a configuration write the user makes afterwards MUST be applied rather than refused

### Requirement: Scope-prefixed registry-qualified resource labels

Resource list rows SHALL display the existing status glyph, a three-cell letter scope column, the resource kind, and `registry/name`, in that order. The scope column SHALL retain `O` for optional organization defaults, `G`, `P`, `L`, their combinations, `P-`, and `R`, with a blank column for available or malformed rows. It SHALL NOT use word-based scope chips or omit scope information to fit a row. The registry prefix SHALL use the recorded display name, otherwise the registry URL's last segment without its `.git` suffix, otherwise `(local)`, and SHALL NOT append registry subpaths. The detail pane SHALL retain complete registry URL and path information. Selected and unselected rows SHALL use the same label content, keep long names readable at supported dimensions, preserve Unicode, escape hostile terminal data, and highlight name matches at the correct positions after the prefix.

#### Scenario: Aligned safe labels at normal and narrow sizes

- **WHEN** configured, optional-organization, multi-scope, locally excluded, required, available, and malformed rows render selected and unselected at normal and minimum supported sizes, including missing registry metadata, registry subpaths, long Unicode names, search matches, and hostile registry text
- **THEN** rows show the aligned letter scope (`O` for optional organization defaults, `G`/`P`/`L`/combinations, `P-`, `R`) before kind and registry-qualified name, blank scopes remain aligned, subpaths are omitted, hostile text appears as visible escapes, complete names remain readable, and highlights apply to matching name characters rather than the prefix

### Requirement: Frame-paced list integration preserves TUI lifecycle outcomes

The normal TUI program SHALL use resource-list wheel presentation pacing without changing other panes' wheel behavior, editor handoff, interruption handling, or terminal restoration. A failed sync-and-quit operation SHALL still return its sanitized error with the original error identity after terminal restoration.

#### Scenario: Pacing retains terminal and error ownership

- **WHEN** the normal TUI program exits after paced resource-list input, including a sync-and-quit failure, an interrupt, or an editor handoff followed by exit
- **THEN** it MUST retain the existing terminal-restoration and interruption behavior
- **AND** a sync-and-quit failure MUST remain detectable through its original error identity without exposing raw terminal controls
- **AND** wheel input in other panes MUST keep its existing immediate rendering and routing

### Requirement: Bounded selectable grouping and bulk modals

Source and Kind sections and their nesting SHALL render within supported dimensions without changing existing scope-prefixed registry-qualified resource labels. Section labels, filters, and modal content SHALL sanitize terminal control data and preserve printable Unicode. View settings and bulk toggle SHALL use the existing bounded modal frame and keep necessary choices, confirmation, cancellation, and hard-quit controls reachable at 50×12, 80×24, and 120×34.

#### Scenario: Groupings and modals remain safe at supported sizes

- **WHEN** each grouping and either new modal renders at minimum and common terminal sizes with long Unicode or hostile source labels, paths, and filters
- **THEN** rendered output SHALL fit physical bounds, hostile controls SHALL be escaped, nested sections and resource scope columns SHALL remain readable, and required modal actions SHALL remain reachable

### Requirement: Malformed rows keep their registry

A malformed resource row SHALL carry the registry metadata of the configured
source whose catalog reported it, so its label uses that registry's display
name like any other row, its detail names the registry, and same-named
malformed resources from different sources remain distinct rows with distinct
identities. Only a malformed resource whose catalog matches no configured
source SHALL fall back to the `(local)` prefix.

#### Scenario: Malformed rows name their registry

- **WHEN** a configured Git source reports a malformed resource, and another
  source reports a malformed resource with the same name
- **THEN** each row MUST be labelled with its own registry's display name
  rather than `(local)`, and the two rows MUST have distinct identities
- **AND** a malformed resource from a catalog with no configured source MUST
  still be labelled `(local)`

### Requirement: Malformed rows show their kind

A malformed TUI row SHALL show the kind its failed load was for in its label and detail, and SHALL show `unknown` when the failure was not classified by kind.

#### Scenario: Malformed rows show their kind

- **WHEN** a registry reports a malformed command and an unclassified malformed entry
- **THEN** the command's row MUST be labelled `command <registry>/<name>`, and its detail MUST show `Kind: command`
- **AND** the unclassified entry MUST be labelled with kind `unknown`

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

### Requirement: MCP detail pane falls back to a secret-safe connection summary

When the TUI detail pane displays an MCP server whose `Description` is empty and whose canonical resource is loaded, it SHALL display a sanitized summary of its remote endpoint URL (without credentials) or stdio command instead of leaving the description area blank. It SHALL NEVER render environment variable values, HTTP header values, or OAuth client secrets in that fallback summary. If the stdio command contains whitespace, the detail pane SHALL omit the fallback rather than guess where an executable path ends and inline arguments begin.

#### Scenario: Undescribed MCP server renders a secret-safe summary in detail

- **WHEN** a user selects an MCP server with an empty description that configures either a remote URL with secret headers or an unambiguous stdio command with secret environment variables
- **THEN** the detail pane MUST show the sanitized remote URL or stdio command summary
- **AND** it MUST NOT display header values, environment variable values, or OAuth secrets

### Requirement: Framed Marketplace risk-consent dialog with explicit finding summary

When a prepared Marketplace installation requires risk acceptance for security findings, the TUI SHALL render a bounded modal frame stating the finding count and reason, a scrollable sanitized findings preview, and explicit `[Y] Install` and `[N] Cancel` controls inside the frame across 50×12, 80×24, and 120×34. Pressing `y` SHALL commit the prepared plan; `n` or `esc` SHALL cancel with no writes.

#### Scenario: Consent modal leads with finding summary and in-modal controls

- **WHEN** a user installs a Marketplace resource whose verified plan has security findings at 50×12, 80×24, or 120×34
- **THEN** the TUI MUST render a framed modal stating the finding count and confirmation reason, a scrollable findings preview, and explicit `y` Install / `n` Cancel controls inside the modal frame
- **AND** pressing `n` or `esc` MUST cancel with no writes while pressing `y` MUST commit that exact prepared plan

### Requirement: Notifications never obscure detail-pane text or modals

Live TUI notifications SHALL render inside a dedicated non-overlapping notification strip rather than being stamped over detail-pane text or open modals. The strip SHALL remain bounded to at most three live notifications, expire entries independently, sanitize terminal control bytes, and preserve required list, detail, modal, and footer controls at 50×12, 80×24, and 120×34.

#### Scenario: Live notifications do not cover detail-pane content

- **WHEN** one to three notifications are active while viewing the list in either summary layout at 80×24 or 120×34
- **THEN** every line of the detail pane and footer MUST remain unobscured by notification text
- **AND** notifications MUST remain bounded to three entries and disappear when their timers expire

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

### Requirement: Prerequisite detail sections

The TUI detail pane SHALL show a "Requires" section listing each valid declared prerequisite of the shown resource in declaration order with exactly one marker: `met` when a selected resource with the same kind and name satisfies it, `implied` when an expansion-selected implied resource satisfies it, `preview` when expansion is disabled and the prerequisite is in the implied preview, `excluded` when its unmet reason is `excluded`, and `unmet` for any other unmet reason. The detail pane SHALL show a "Required by" section listing the selected dependents recorded in prerequisite provenance, never derived from collection provenance. A section with no entries SHALL NOT be shown. Malformed prerequisite declarations SHALL keep their existing diagnostic. Registry-authored text SHALL remain terminal-escaped and credential-bearing source hints SHALL be redacted before display.

#### Scenario: Requires section marks each prerequisite state

- **WHEN** a shown resource declares prerequisites that are met, implied, previewed, excluded, and unmet
- **THEN** the Requires section MUST list them in declaration order, each with its one corresponding marker

#### Scenario: Required by section uses prerequisite provenance

- **WHEN** a shown resource is required by selected resources and is also a collection member
- **THEN** the Required by section MUST list the requiring resources
- **AND** collection membership MUST remain shown as collection provenance and MUST NOT appear in Required by

#### Scenario: Resources without relationships show no prerequisite sections

- **WHEN** a shown resource has no valid declared prerequisites and no dependents, or only malformed declarations
- **THEN** neither section MUST be shown
- **AND** a malformed declaration MUST keep its existing diagnostic

#### Scenario: Prerequisite text is escaped and redacted

- **WHEN** a prerequisite or dependent carries terminal control sequences or a credential-bearing source hint
- **THEN** the detail pane MUST render the text terminal-escaped and the credential redacted

### Requirement: Prerequisite list markers

A TUI list row for an implied resource selected by expansion SHALL carry a `req` badge beside any existing collection badge. A row whose resource has an unmet prerequisite SHALL carry a warning marker. A resource present only in the implied preview SHALL NOT carry a `req` badge. Rows with no prerequisite relationship SHALL render unchanged.

#### Scenario: Implied and unmet rows are marked

- **WHEN** the list contains an implied resource selected by expansion and a resource with an unmet prerequisite
- **THEN** the implied row MUST carry a `req` badge and the requiring row MUST carry a warning marker

#### Scenario: Preview-only and unrelated rows are not marked

- **WHEN** expansion is disabled and a resource appears only in the implied preview, and another row has no prerequisite relationship
- **THEN** the preview resource MUST NOT carry a `req` badge
- **AND** the unrelated row MUST render unchanged
