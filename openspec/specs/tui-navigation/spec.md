# tui-navigation Specification

## Purpose
Defines keyboard browsing, deterministic search, selection continuity, and reachable help for the resource-focused terminal interface.

## Requirements

### Requirement: Safe search input

The TUI SHALL route typed and bracketed-pasted query text only to the focused search input. A paste SHALL NOT dispatch keyboard shortcuts or affect a modal or the resize-required view. Local filtering and debounced remote Marketplace search SHALL follow `session-navigation`.

#### Scenario: Paste in search

- **WHEN** a user pastes text containing action shortcut characters into focused search
- **THEN** the list filters and the remote search debounces without invoking those actions

#### Scenario: Paste outside search

- **WHEN** a modal is focused or the terminal is below 50×12
- **THEN** pasted search text neither changes search state nor triggers actions

### Requirement: Reachable keyboard help
The TUI SHALL expose every help binding through vertical scrolling at the supported minimum size, preserve the scroll offset across close and reopen, and keep close and hard-quit hints visible.

#### Scenario: Narrow help
- **WHEN** a user opens help in a 50×12 terminal and scrolls to the final group, then closes and reopens it
- **THEN** every binding is reachable and the scroll offset and quit hints remain available

### Requirement: Visible applied filter

The TUI SHALL clear an applied filter when Esc is pressed in the resource list. Query/count visibility and resuming the current query SHALL follow `session-navigation`.

#### Scenario: Confirmed filter

- **WHEN** a user confirms a query with Enter and then presses Esc in the list
- **THEN** the query and match count remain visible until Esc, which restores the unfiltered list

#### Scenario: Refine a filter

- **WHEN** a user starts search while a filter is applied
- **THEN** the search input opens with the current query and the filter is unchanged

### Requirement: Single status-grouped resource list

The TUI SHALL open directly into one resource list with no top-level tab bar or alternative scope or registry view. It SHALL support selectable Source and Kind grouping without reserving a tab line. Removing the tab bar SHALL give its line to resource content without exceeding supported terminal dimensions. Surface-neutral grouping and list behavior SHALL follow `session-navigation`.

#### Scenario: Single status list at minimum size

- **WHEN** the TUI displays configured and available resources with default preferences at 50 columns by 12 rows, folds a status section, applies and clears a search, and accepts a reload
- **THEN** only status sections are displayed without a tab bar, the list has one more content line than a layout reserving a tab line, and folding, search ranking, and stable selection remain usable within the terminal bounds

### Requirement: Former tab shortcuts are inactive

The resource list SHALL NOT switch views or change navigation state when the user presses `1`, `2`, `3`, `tab`, or `shift+tab`. Help, footer, and command palette SHALL NOT advertise tab switching. Modal field navigation SHALL retain its native `tab` and `shift+tab` behavior.

#### Scenario: Former tab keys leave list state unchanged

- **WHEN** a user presses the former tab shortcuts while browsing the resource list, then opens help, the command palette, and a multi-field modal
- **THEN** the shortcuts leave list selection, filter, folds, and grouping unchanged, help and palette contain remaining supported actions but no tab switches, and Tab can still move between modal fields

### Requirement: Single-view resource browsing

The resource list SHALL support resource inspection, search, section folding, and scrolling within the selected grouping without requiring tabs or a view switch.

#### Scenario: Browse inspect search fold and scroll in one view

- **WHEN** a user opens a list longer than the terminal, inspects a resource, searches for it, clears the query, folds and expands its section, and scrolls to a resource below the initial viewport
- **THEN** the resource detail, search result, restored section, and scrolled resource remain reachable in the selected grouping

### Requirement: Command palette typing remains distinct from navigation

The command palette SHALL append ordinary typed characters to its focused query, including `j` and `k`. Only the up and down arrow keys SHALL move the palette's match cursor.

#### Scenario: j and k remain query text

- **WHEN** the command palette has multiple matching actions, its match cursor is not at the first action, and the user types `j` or `k`
- **THEN** each character SHALL be appended to the palette query without dispatching an action, while up and down arrows continue to move the match cursor

### Requirement: Selectable resource groupings

The primary grouping SHALL be Status, Source, or Kind. The secondary grouping SHALL be None, Kind, or Source, excluding the primary axis; Status SHALL NOT be secondary. Source identity SHALL distinguish normalized URL, ref, and full normalized configured registry subpath. Source sections SHALL use registry display name or URL-derived repository name with the full subpath, or `(local)` without registry metadata; they SHALL sort by label then identity. Kind sections SHALL order Skills, Commands, Subagents, Hooks, MCP servers, Collections, Rules, then unknown kinds alphabetically. Leaf rows SHALL sort alphabetically without a filter and by existing search relevance with deterministic ties when filtered; empty sections SHALL be omitted.

#### Scenario: All grouping combinations retain distinct resources

- **WHEN** the user selects every valid primary and secondary combination over mixed kinds and sources, including equal source labels with different refs or normalized subpaths and unknown kinds
- **THEN** every resource SHALL appear once, nesting and section order SHALL follow the selected axes, equal labels SHALL remain distinct and deterministic, and empty sections SHALL be absent

### Requirement: Pinned attention outside Status grouping

When the primary grouping is not Status, Pending sync, Stale, Broken, and Malformed rows SHALL move into one top Needs attention section, ordered by the Status bucket order then name. Required and Available rows SHALL remain in their normal groups with existing status glyphs. The attention section SHALL NOT duplicate resources.

#### Scenario: Attention rows move without duplication

- **WHEN** Source or Kind is primary and the list contains attention statuses alongside Required and Available resources
- **THEN** attention rows SHALL appear only in the top Needs attention section in status then name order, other rows SHALL remain grouped, and an empty attention section SHALL be omitted

### Requirement: Grouping-aware search folds and selection

Search metadata SHALL include resource kind and the displayed source label under every grouping, retaining existing name-versus-metadata ranking. Search SHALL hide sections without matches and expose matching rows while preserving session fold state separately for every grouping combination. Switching grouping SHALL retain the selected resource when visible, otherwise select its containing visible section, otherwise the first item. Clearing search SHALL restore saved folds; no matches SHALL leave a valid empty selection state.

#### Scenario: Kind and source searches work across groupings

- **WHEN** a query matches only a resource kind or source label under any supported grouping, or has no matches
- **THEN** matching resources SHALL remain reachable with existing metadata-only ranking and highlighting rules, nonmatching sections SHALL be hidden, and no matches SHALL leave an empty list without an invalid cursor

#### Scenario: Grouping changes preserve folds and resource selection

- **WHEN** a resource is selected, the user changes grouping to one where its parent is folded, then returns to a previously folded grouping and applies and clears search
- **THEN** selection SHALL follow the resource or its visible enclosing section, each grouping combination SHALL restore its own saved folds, and search SHALL NOT overwrite them

### Requirement: Query-local category folding

The TUI SHALL initially expand matching categories when a nonempty query begins or changes. After the query is confirmed, all existing category fold controls SHALL operate on the filtered list without changing the query, match count, or saved browsing folds. Enter on a category header SHALL toggle its expansion and keep that header selected in the resource list. Search folds SHALL survive accepted reloads and remote results for the unchanged query, including when the selected header is the first item. Reopening the same query SHALL preserve its folds. Clearing the query SHALL discard search folds and restore browsing folds. An empty or no-match result SHALL remain safe to navigate and fold.

#### Scenario: Fold a category in applied search

- **WHEN** a user confirms a fuzzy query, selects a matching category header, and collapses then expands it with Enter or another existing fold control
- **THEN** the category's matching children SHALL hide then reappear, the header SHALL remain selected for header-local controls, the query and match count SHALL remain unchanged, and saved browsing folds SHALL not change

#### Scenario: Change query reveals previously folded matches

- **WHEN** a user starts search with browsing categories folded, folds a category in the applied search, reopens that query, then changes it or clears it
- **THEN** initial search SHALL reveal matching children, reopening the unchanged query SHALL retain search folds, a changed query SHALL reveal matching children again, and clearing SHALL restore the pre-search browsing folds even after expanding all search categories

#### Scenario: Refresh retains search folds and header selection

- **WHEN** accepted remote results or a reload rebuild an applied search while a folded category header is selected, including the first header
- **THEN** that category SHALL remain folded and selected with its matching children hidden, while other expanded categories SHALL display their matching results

#### Scenario: Empty search results tolerate folding

- **WHEN** a query has no matches and the user invokes category fold controls, changes the query to one with matches, or clears it
- **THEN** no invalid selection or resource action SHALL occur, matching categories SHALL appear expanded for the changed query, and clearing SHALL restore the saved browsing folds

### Requirement: Source-anchored local resource inspection

The TUI SHALL browse local disk resources from their ingested source bundle, whether the configured registry path is absolute or relative. Primary previews, supporting-file browsing, and captured preview content MUST remain independent of the consumer working directory and MUST NOT substitute same-named consumer files. Inspection MUST retain existing read bounds and filesystem safety policy, fail visibly for missing or unsafe content, and leave source files, configuration, acquisition locks, and materialized resources unchanged. Marketplace inspection and authoritative exact Git snapshot content MUST retain their existing source identity.

#### Scenario: Local disk resources remain browsable outside their registry

- **WHEN** a user opens a skill or file-backed resource from an absolute or relative local registry path while the consumer working directory is elsewhere
- **THEN** the TUI MUST show the correct source tree and primary preview, allow supporting-file previews for skills, and capture content from that source

#### Scenario: Consumer files cannot substitute local source content

- **WHEN** the consumer working directory contains different files at the same bundle-relative paths as a local resource
- **THEN** the TUI MUST browse and capture the registry content rather than the consumer files, without changing either source or consumer state

#### Scenario: Missing or unsafe local content fails read-only

- **WHEN** a local resource's primary content disappears or its preview payload becomes unsafe under the existing filesystem policy after discovery
- **THEN** inspection MUST fail visibly without displaying substituted or unsafe payload content or changing source files, configuration, acquisition locks, or materialized resources

#### Scenario: Authoritative remote inspection paths remain unchanged

- **WHEN** a user inspects verified Marketplace content or an exact Git snapshot whose display path differs from its authoritative source path
- **THEN** inspection MUST continue to use that verified or exact content rather than consumer files or a logical display-cache path

### Requirement: Reload selection follows the resource

When an accepted reload changes the catalog that loads a selected resource,
such as a write that creates the missing acquisition lock or an update that
moves the locked commit, the TUI SHALL restore the list selection and an open
detail view to that resource by its kind, name, and source URL, ref, and path.
When that identity matches more than one row, the TUI SHALL NOT guess between
them and SHALL keep the existing position-based selection.

#### Scenario: Selection survives a reload that locks its source

- **WHEN** a user enables a resource from a Git source that has no acquisition
  lock yet, and the write creates the lock so the reload loads that source from
  its locked snapshot
- **THEN** after the authoritative reload the enabled resource MUST remain
  selected in the list, and an open detail view MUST stay on it
- **AND** when another row shares that resource identity, the reload MUST NOT
  move the selection to either of them on that basis

### Requirement: A list that fits shows every row

When every row of the resource list fits within the list viewport, the TUI
SHALL show the list from its first row. Keeping a selection on its previous
screen line across a reload SHALL apply only while the list overflows the
viewport, so rows are never hidden above the viewport while the list has room
for them.

#### Scenario: Reload with room for every row shows the whole list

- **WHEN** a section header lower in the list is selected and a reload inserts
  rows above it, and every row still fits within the viewport
- **THEN** the list MUST start at its first row, showing every section, and the
  same header MUST remain selected

### Requirement: Kind-aware Marketplace search

TUI search SHALL match resource kind identifiers and displayed kind labels case-insensitively for configured and uninstalled Marketplace resources, independently of their names and descriptions. A kind query SHALL reach every matching discoverable resource across result pages and configured allowed endpoints. The existing slash shortcut SHALL open search without becoming part of the query.

#### Scenario: Every kind query discovers all Marketplace matches

- **WHEN** a user presses `/` and types any supported resource kind with configured and uninstalled resources whose names and descriptions contain no kind text
- **THEN** all resources of that kind MUST be reachable in the filtered list, including Marketplace matches beyond the first page and across configured allowed endpoints
- **AND** `/mcp` MUST reach all MCP servers and `/command` MUST reach all commands through this same generic behavior
- **AND** mixed-case kind queries MUST match the same kinds

#### Scenario: Other kinds retain additive text matching

- **WHEN** a user searches for another supported kind identifier or displayed kind label, or searches for a resource by name or metadata
- **THEN** kind-only matches MUST be included alongside existing text matches with existing name-before-metadata ranking, deterministic ties, grouping, and highlighting
- **AND** a kind-only match MUST NOT highlight unrelated name characters

### Requirement: Kind discovery preserves search lifecycle

Kind-aware Marketplace discovery SHALL preserve immediate local filtering, debounced remote requests, endpoint policy, and cancellation of superseded results. Discovery SHALL NOT install resources or edit authored configuration, acquisition locks, or materialized files.

#### Scenario: Superseded kind search cannot replace current results

- **WHEN** a kind search is delayed and the user changes or clears the query before it completes
- **THEN** late results MUST NOT replace the current filter, selection, or browse inventory
- **AND** a no-match query and clearing search MUST retain safe navigation and the existing saved-fold behavior

#### Scenario: Failed kind discovery preserves usable local results

- **WHEN** one configured Marketplace endpoint fails or is denied during a kind search
- **THEN** local matches and successful allowed endpoints MUST remain usable with visible failure diagnostics
- **AND** denied endpoints MUST NOT be contacted and discovery MUST NOT change authored configuration, acquisition locks, or materialized files

### Requirement: Collection members are visible in detail and expandable inline

The TUI SHALL list a collection's members and included sub-collections in the detail pane for Git/local and Marketplace collections. Discovery-only Marketplace collections SHALL load and verify their exact collection manifest read-only and fail closed on fetch or digest errors. Collections with known members SHALL render as expandable parent rows (`▼`/`▶`) across Status, Source, and Kind groupings.

#### Scenario: Expanding a collection shows its MCP servers and skills

- **WHEN** a user views a collection containing an MCP server and a skill in Status or Kind grouping and expands it (or views its detail pane)
- **THEN** the detail pane MUST list the contained MCP server and skill with their kinds
- **AND** expanding the collection row in the list MUST reveal indented member rows under the collection without fabricating unverified members

#### Scenario: Discovery-only Marketplace collection inspection stays read-only and fails closed

- **WHEN** a user inspects a discovery-only Marketplace collection whose manifest fetch succeeds or fails digest verification
- **THEN** a verified manifest MUST display its members read-only without writing config, lock, or harness files
- **AND** a failed or digest-mismatched manifest MUST report an actionable inspection error without showing unverified members

### Requirement: Adapters subgroup resources per adapter

Under the top-level `Adapters` section, the TUI resource list SHALL render one foldable subgroup header per adapter displaying the adapter ID and matching row count, with that adapter's status row and resource rows nested beneath it. Folding one adapter subgroup SHALL hide only that adapter's rows while leaving sibling adapters unchanged, folding `Adapters` SHALL hide all adapter subgroups, and search filtering SHALL show only adapters with matching rows while restoring pre-search fold state when the filter clears.

#### Scenario: Adapters subgroup resources per adapter with independent folding and search

- **WHEN** the TUI displays resources across multiple adapters, the user folds one adapter subgroup, searches for a resource belonging to that adapter, and clears the search
- **THEN** each adapter MUST appear as its own foldable subgroup nested under `Adapters` with its row count
- **AND** folding one adapter subgroup MUST hide only its rows while keeping sibling adapter subgroups expanded
- **AND** searching MUST show only adapters with matching rows and clearing the search MUST restore the pre-search fold state

### Requirement: Adapter rows preserve safety, accuracy, and searchability in the TUI

The TUI SHALL preserve configured adapter IDs when saving target harnesses from the harness modal, prevent unsupported `Space` toggling on adapter profile and status rows and `Adapters` section headers, allow eligible individual adapter resources to toggle subject to the verification and consent rules for adapter resources, display accurate adapter/resource kinds and owned-file drift in the list and preview pane, include matched adapter rows in the search match count with accurate enabled/disabled/adapter/drift search text, and preserve leading indentation on wrapped list continuation lines.

#### Scenario: Harness modal preserves adapters and adapter rows report accurate kind, drift, search, and toggle guards

- **WHEN** a user views adapters and drifted adapter resources in the TUI, searches for adapter status or drift terms, presses `Space` on an adapter profile or status row or an `Adapters` section header, and saves a harness change in the Harness modal (`H`)
- **THEN** the preview pane SHALL show the adapter or resource kind (`adapter` or `<adapter>/<kind>`) and advertise `space = toggle` only on eligible individual adapter resources, drifted resources SHALL display warning status and match `drift` queries, the search bar SHALL include matched adapter rows in its match count, `Space` on the guarded rows and section headers SHALL toast without opening a toggle modal, wrapped list rows SHALL preserve indentation, and saving the Harness modal SHALL keep existing adapter IDs in config

### Requirement: TUI Marketplace discovery and interactive toggle for adapter resources

The TUI SHALL surface Marketplace `adapter` and `<adapter>/<kind>` resources in startup browse and search results, allow interactive `Space` install and removal of adapter resources in user config with full Marketplace verification and security-finding consent, expose adapter actions in the command palette and help, and keep `Adapters` pinned under View Settings grouping changes. Interactive `adapter trust` and `adapter retire` SHALL remain CLI-only.

#### Scenario: Browse, search, and toggle a Marketplace adapter resource from the TUI

- **WHEN** a user opens the TUI against a Marketplace serving `adapter` and `<adapter>/<kind>` resources, searches for an adapter resource, toggles it with `Space`, and opens the command palette (`:`) and help (`?`)
- **THEN** the adapter and resource SHALL appear in `Available` and search results, `Space` SHALL update user config and lock after any required finding consent without auto-trusting an untrusted adapter, palette and help SHALL list adapter actions, and View Settings grouping changes SHALL keep `Adapters` pinned

### Requirement: Full-width adapter detail, drift-aware TUI sync, and actionable trust remediation

The TUI SHALL render adapter and adapter-resource full detail (`Enter`) across the full width with word wrapping and a visible `esc/q back` hint at 80×24, SHALL reflect adapter drift and pending adapter changes in the footer status and `s` sync action without auto-trusting adapters, SHALL display `agent-marketplace adapter trust <id> --enable` remediation in Warnings (`e`) for untrusted adapters, and SHALL avoid repeating the adapter ID prefix on child rows under an adapter subgroup.

#### Scenario: Full-width adapter detail, drift-triggered sync, and trust remediation in TUI

- **WHEN** a user opens full detail (`Enter`) on an adapter resource at 80×24, views an untrusted adapter's warning (`e`), and views a drifted or pending adapter resource in the list before pressing `s`
- **THEN** full detail SHALL render full-width with word wrapping and visible `esc/q back`, Warnings (`e`) SHALL direct the user to `agent-marketplace adapter trust <id> --enable`, child rows SHALL omit the redundant adapter ID prefix, and the footer SHALL show out-of-sync state so `s` triggers adapter sync without auto-trusting untrusted adapters
