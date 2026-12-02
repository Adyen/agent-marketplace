# gui-shell Specification

## Purpose
Defines the desktop GUI workspace, refresh lifecycle, accessible controls, version notices, telemetry surface, and boundaries on configuration editing.

## Requirements

### Requirement: User-scope-only workspace

The GUI SHALL read and write only the user-personal configuration root and SHALL treat the Consumer organization configuration as read-only. It SHALL NOT read or write repository-committed or personal-local configuration and SHALL NOT depend on the launch directory.

#### Scenario: Launch directory does not change the GUI workspace

- **WHEN** the GUI starts from a directory containing repository-committed or personal-local configuration
- **THEN** it SHALL resolve the same user-personal workspace as when launched elsewhere
- **AND** it SHALL NOT read or write either repository or personal-local configuration
- **AND** Consumer organization configuration SHALL remain unchanged

### Requirement: Single GUI instance

Only one GUI instance SHALL own the desktop workspace. A second launch SHALL focus the running window and hand any launch request to it.

#### Scenario: Second launch focuses the running instance

- **WHEN** the GUI is already running and another launch request is received
- **THEN** the existing window SHALL be focused
- **AND** the launch request SHALL be handed to that instance rather than opening a second workspace

### Requirement: Explicit and focus-triggered refresh

The GUI SHALL provide explicit refresh through Command-R without a visible refresh control, reload after its own successful mutation, and perform an ordinary reload when the window regains focus. Ordinary reload behavior SHALL follow `session-startup` and retain the current view until final assessment. The GUI SHALL NOT use file watching.

#### Scenario: Refresh and focus reload use ordinary snapshot behavior

- **WHEN** the user presses Command-R, the window regains focus, or the GUI completes one of its own mutations
- **THEN** the session SHALL reload using the ordinary reload behavior in `session-startup`
- **AND** an accepted resource list SHALL remain visible until the final assessed snapshot is accepted

#### Scenario: External file changes require a refresh trigger

- **WHEN** configuration changes outside the GUI while it is unfocused
- **THEN** the GUI SHALL load the change on an explicit refresh or when the window regains focus
- **AND** it SHALL NOT watch files for changes

### Requirement: Accessible keyboard-operated controls

Every GUI action except refresh SHALL be available through visible controls, and every action SHALL be operable using only a keyboard. Refresh SHALL be available through Command-R without a visible control. Controls SHALL have accessible names, and user-facing text SHALL be in English.

#### Scenario: All actions are keyboard reachable and named

- **WHEN** a user operates the GUI without a pointer
- **THEN** every action SHALL be reachable and operable by keyboard
- **AND** every control SHALL expose an accessible name in English
- **AND** refresh SHALL be available through Command-R without a visible refresh control

### Requirement: Newer-version availability notice

The GUI SHALL decide whether its version is outdated by the build-kind rules of `upgrade-notice` "Newer releases are detected by build kind", comparing it with the latest stable release on the project's public GitHub Releases, and SHALL display a notice while a newer release is known. It SHALL make no release request and show no notice when `AGENT_MARKETPLACE_NO_UPDATE_CHECK` or `CI` is set to a non-empty value or the effective `update_check.enabled` setting under `upgrade-notice` is `false`. It SHALL NOT download an update until the user activates the notice's update action. A failed version check SHALL be silent. When the build has no package format, or the latest release publishes no asset for this build's package format and architecture, the notice SHALL offer only a link to the release page.

#### Scenario: New stable release is available

- **WHEN** release checking is enabled and the latest stable public GitHub release is newer than the running GUI version
- **THEN** the GUI SHALL display an availability notice naming the newer release
- **AND** it SHALL NOT download the release before the user activates the update action

#### Scenario: Version check fails

- **WHEN** release checking is enabled and the latest stable release cannot be checked
- **THEN** the GUI SHALL continue without an error notice or update download

#### Scenario: Organization disables release checking

- **WHEN** Consumer organization configuration sets `update_check.enabled: false` and user-personal configuration does not set it
- **THEN** the GUI SHALL make no network request for release availability
- **AND** it SHALL show no newer-version notice

#### Scenario: Update checking is suppressed

- **WHEN** `AGENT_MARKETPLACE_NO_UPDATE_CHECK` or `CI` is set to a non-empty value, or user-personal configuration sets `update_check.enabled: false`
- **THEN** the GUI SHALL make no network request for release availability
- **AND** it SHALL show no newer-version notice

#### Scenario: Unpackaged build links to the release page

- **WHEN** a newer release is known and the running GUI was not built as a macOS app, RPM, or DEB package
- **THEN** the notice SHALL offer a link to the release page and no in-app update

### Requirement: GUI telemetry surface

GUI telemetry SHALL identify the command surface as `gui` and retain the TUI's action, view, and Resource-kind event semantics. It SHALL obey the same Telemetry level, Community telemetry consent, and Organization telemetry policy as other commands.

#### Scenario: GUI actions use existing telemetry policy

- **WHEN** GUI telemetry is emitted for an action, view, or Resource kind
- **THEN** it SHALL use the corresponding TUI event attributes with command surface `gui`
- **AND** disclosure SHALL follow the effective Telemetry level, Community telemetry consent, and Organization telemetry policy

### Requirement: No raw configuration editor

The GUI SHALL NOT provide an action that edits raw configuration text.

#### Scenario: Configuration actions do not open a raw editor

- **WHEN** a user browses GUI actions or opens configuration settings
- **THEN** no action SHALL open a raw configuration editor

### Requirement: Quit confirms only unsynced or running work

Quitting the GUI from its quit control or a native window close request SHALL exit without a confirmation when there are no pending changes and no operation is running or being requested. When pending changes exist or an operation is running or being requested, the GUI SHALL show the quit confirmation, which keeps its affirmative, negative, and cancel paths.

#### Scenario: Quit with nothing pending exits immediately

- **WHEN** a user quits with zero pending changes and no running or requested operation
- **THEN** the GUI SHALL exit without showing a confirmation
- **AND** no sync SHALL be started

#### Scenario: Quit with pending or running work confirms

- **WHEN** a user quits while pending changes exist or an operation is running or being requested
- **THEN** the GUI SHALL show the quit confirmation before exiting

### Requirement: Selectable GUI view grouping

The GUI SHALL offer a toolbar View menu with Group by choices Status, Source, and Kind and Then by choices None, Kind, and Source excluding the primary axis. A choice SHALL apply immediately; choosing a primary axis equal to the current secondary axis SHALL reset the secondary axis to None. Section identity, labels, ordering, nesting, the pinned Needs attention section, leaf ordering, and search behavior SHALL follow the grouping requirements of `tui-navigation`. Folds SHALL be session-only and kept separately for each grouping combination. Changing grouping SHALL keep the selected resource when it is visible, otherwise select its deepest visible enclosing section, otherwise the first item. The sidebar SHALL list the top-level sections of the current grouping other than the pinned Needs attention section, which its Needs attention filter covers; under Kind grouping it SHALL omit the section list, which its Kind filter list covers. The GUI SHALL persist the choice in GUI-local storage, restore it on the next launch, and use Status and None when the stored value is absent, malformed, or invalid, or when storage is unavailable. Choosing a grouping SHALL NOT issue a local API request or write the TUI view preference file, authored configuration, or acquisition locks.

#### Scenario: Every valid grouping combination retains distinct resources

- **WHEN** the user selects each valid Group by and Then by combination over resources with mixed kinds, sources whose labels are equal but whose refs or subpaths differ, unknown kinds, and attention statuses
- **THEN** every resource SHALL appear once, sections SHALL nest and order by the selected axes with Needs attention pinned first outside Status grouping, empty sections SHALL be absent, the sidebar SHALL list the top-level sections other than Needs attention and none under Kind grouping, and the primary axis SHALL NOT be offered as Then by

#### Scenario: Grouping changes preserve folds and selection

- **WHEN** a resource is selected and the user switches to a grouping whose enclosing section is folded, returns to an earlier grouping, and applies and clears a search
- **THEN** the selection SHALL follow the resource or its deepest visible enclosing section, and each grouping combination SHALL restore its own folds

#### Scenario: Grouping choice persists locally without workspace writes

- **WHEN** the user changes the grouping and the GUI restarts, or the stored choice is malformed, invalid, or unavailable
- **THEN** the GUI SHALL restore the stored choice or use Status and None, and changing the grouping SHALL issue no local API request

### Requirement: In-app update on macOS

When a newer release is known, the running GUI is a packaged macOS app that is not running from App Translocation or a mounted disk image, its containing directory is writable, and the release publishes the macOS `.zip` with a `SHA256SUMS` entry, the notice SHALL offer an update action. Activating it SHALL download that release's `.zip` and `SHA256SUMS`, verify the archive digest, and verify that the extracted app has the running app's bundle identifier, the release's version, and a valid code signature. The GUI SHALL then apply the "Quit confirms only unsynced or running work" rules before replacing itself; cancelling SHALL leave the running app unchanged. After an accepted quit it SHALL replace the running app with the verified app and launch the new version. A download, verification, or replacement failure SHALL leave the running app usable and unchanged, SHALL show an error in the notice, and SHALL allow the user to retry.

#### Scenario: User updates the app in place

- **WHEN** an eligible packaged macOS app shows a newer release and the user activates the update with no unsynced or running work
- **THEN** the GUI SHALL download and verify the release's `.zip`
- **AND** it SHALL replace the running app at the same location and launch the new version
- **AND** the new version SHALL report the release version

#### Scenario: Corrupted update download is rejected

- **WHEN** the downloaded `.zip` does not match its `SHA256SUMS` entry, or the extracted app has a different bundle identifier, a different version, or an invalid signature
- **THEN** the GUI SHALL NOT replace the running app
- **AND** it SHALL show an update error in the notice and offer a retry

#### Scenario: Pending work requires confirmation before the update

- **WHEN** the user activates the update while unsynced or running work exists
- **THEN** the GUI SHALL ask for the same confirmation as a quit
- **AND** cancelling SHALL leave the running app and its version unchanged

#### Scenario: Ineligible location falls back to a browser download

- **WHEN** a newer release is known and the packaged macOS app runs from App Translocation, a mounted disk image, or a directory it cannot write
- **THEN** the notice SHALL offer to open the release's `.dmg` download in the browser instead of an in-app update
- **AND** for App Translocation or a mounted disk image, it SHALL tell the user to move the app to Applications to enable updates

### Requirement: Verified package handoff on Linux

When a newer release is known, the running GUI was built as an RPM or DEB package, and the release publishes the package of that format for the running architecture with a `SHA256SUMS` entry, the notice SHALL offer an update action. Activating it SHALL download that package and `SHA256SUMS`, verify the package digest, save the package in the user's download directory, open it with the desktop's default handler, and ask the user to restart the GUI after installing. A package that fails verification SHALL be deleted and SHALL NOT be opened. When the handler cannot be opened, the notice SHALL show the saved package path and a link to the release page.

#### Scenario: User hands the verified package to the software installer

- **WHEN** an RPM- or DEB-packaged GUI shows a newer release and the user activates the update
- **THEN** the GUI SHALL save the verified package of the same format and architecture in the user's download directory
- **AND** it SHALL open the package with the desktop's default handler
- **AND** it SHALL tell the user to restart the GUI after installing

#### Scenario: Unverified Linux package is not opened

- **WHEN** the downloaded package does not match its `SHA256SUMS` entry
- **THEN** the GUI SHALL delete the download and SHALL NOT open it
- **AND** it SHALL show an update error in the notice and offer a retry

### Requirement: Consistent resource opening

For Marketplace, directory, and Git skill rows, Enter and the Open resource button SHALL both open the inspector when it can show the row's content, and neither SHALL be offered when it cannot.

#### Scenario: Enter and Open resource agree across source kinds

- **WHEN** a user selects a Marketplace, directory, or Git skill row and presses Enter or activates Open resource
- **THEN** both MUST open the inspector when it can show that row's content, and neither MUST be offered when it cannot

### Requirement: Search-independent discovery health

Diagnostics SHALL show Marketplace discovery health that does not depend on the resource search query.

#### Scenario: Discovery health ignores the resource search

- **WHEN** a user views Diagnostics with an empty resource search and again with a non-empty resource search
- **THEN** the Marketplace discovery health shown MUST be identical

### Requirement: Read-only directory and Git skill inspection

When a directory or Git skill row's source content is available, the GUI inspector SHALL open it with `SKILL.md` previewed first and the skill's supporting files browsable. It SHALL read those files only from the captured source root, following a symlink only when it resolves inside that root, and SHALL NOT write configuration, acquisition locks, caches, or materialized files. When the content is missing, a file escapes the source root through a symlink, or a file is a special file, the inspector SHALL show an actionable error, the local API SHALL report `localapi.source_files_unavailable`, and no bytes from outside the source root SHALL be returned.

#### Scenario: Directory and Git skills open read-only in the inspector

- **WHEN** a user opens a directory skill row and a Git skill row whose source content is available, with Enter or with Open resource
- **THEN** the inspector MUST preview `SKILL.md` first, MUST list the supporting files and preview a selected one, and MUST leave configuration, acquisition locks, and materialized files unchanged

#### Scenario: Unsafe or missing local skill source fails actionably

- **WHEN** a user opens a directory or Git skill row whose source content is missing, or whose file escapes the source root through a symlink or is a special file
- **THEN** the inspector MUST show an actionable error that directs the user to fix the source and refresh, and the response MUST NOT contain bytes from outside the source root

### Requirement: Resource rows fit the resource list

A resource row SHALL keep its status warning within the row by truncating it, SHALL NOT cause the resource list to scroll horizontally, and SHALL NOT let the warning overlap the source column.

#### Scenario: Long load-failure warning stays inside its row

- **WHEN** a resource row carries a long load-failure warning and the window is 1024 px wide in the light or dark theme
- **THEN** the resource list's scroll width MUST NOT exceed its client width
- **AND** the warning MUST end before the row's source column begins

### Requirement: Row click reveals the inspector

Clicking a resource row SHALL select it and SHALL unfold the inspector when it is folded. Clicking a row while the inspector is open SHALL keep it open. Keyboard selection SHALL NOT change whether the inspector is folded.

#### Scenario: Clicking a row unfolds a folded inspector

- **WHEN** the inspector is folded and the user clicks a resource row
- **THEN** the inspector MUST unfold and show that resource

#### Scenario: Clicking a row keeps an open inspector open

- **WHEN** the inspector is open and the user clicks another resource row
- **THEN** the inspector MUST stay open and show the newly clicked resource

### Requirement: Disabled resource row indicator

A resource row for a disabled resource SHALL render its check indicator in the warning role. Only resources that are on SHALL render the check indicator in the signal (green) role.

#### Scenario: Disabled and enabled rows use distinct indicator roles

- **WHEN** the resource list shows an enabled resource and a disabled resource
- **THEN** the enabled row's check indicator MUST use the signal role
- **AND** the disabled row's check indicator MUST use the warning role and MUST NOT use the signal role

### Requirement: Plain-language discovery health

Diagnostics SHALL describe each Marketplace endpoint's discovery state in plain words: whether its results are current, saved from an earlier check, or not checked yet, and whether only part of the catalog is shown. It SHALL NOT show the words "fresh" or "truncated".

#### Scenario: Discovery health uses plain wording

- **WHEN** a user views Diagnostics with Marketplace discovery health for endpoints whose results are current, saved from an earlier check, not checked yet, or partial
- **THEN** each endpoint MUST state in plain words whether its results are current and whether only part of the catalog is shown
- **AND** the Marketplace discovery section MUST NOT contain the words "fresh" or "truncated"

### Requirement: Diagnostic copying

The GUI SHALL disable Copy diagnostics when there are no diagnostic messages, and activating the empty-state control SHALL NOT write to the clipboard or show successful-copy feedback.

#### Scenario: Empty diagnostics cannot be copied

- **WHEN** the Diagnostics view contains no messages
- **THEN** Copy diagnostics is disabled
- **AND** clipboard contents remain unchanged and no Copied feedback is shown

### Requirement: Toolbar update indicator

The toolbar SHALL show the Update action before the Sync action, keeping the accessible names "Update" and "Sync". While the latest update availability check reports more than zero resources, the Update action SHALL show that number as a visible indicator. The indicator SHALL be absent when the number is zero, before any check completes, and when the check fails; a failed check SHALL show no error.

#### Scenario: Update shows the available update count

- **WHEN** an update availability check completes and reports that an update would change resources in the user-personal scope
- **THEN** the toolbar MUST show Update before Sync
- **AND** the Update action MUST show the number of resources an update would change
- **AND** the actions' accessible names MUST remain "Update" and "Sync"

#### Scenario: No update indicator at zero, before a check, or after a failed check

- **WHEN** no update availability check has completed, the latest check reports zero resources, or the latest check fails
- **THEN** the Update action MUST NOT show an available-updates indicator
- **AND** the GUI MUST NOT show an error for the failed check

### Requirement: Read-only update availability check

After each final snapshot the GUI accepts at launch, after an explicit refresh, or after its own completed guarded operation or mutation, the session SHALL check the user-personal scope with the same read-only preview as `agent-marketplace update --dry-run` and report how many resources an update would add or change. The check SHALL NOT write authored configuration, acquisition locks, dependency journals, or materialized harness files, and SHALL NOT delay the snapshot or block guarded actions.

#### Scenario: Update availability check writes nothing

- **WHEN** an update availability check runs while a newer revision exists for a user-personal source
- **THEN** authored configuration, acquisition locks, dependency journals, and materialized harness files MUST be byte-identical before and after the check

### Requirement: Stale update availability results are discarded

The session SHALL discard an update availability result when a guarded operation or mutation started after the check began.

#### Scenario: Update availability result from before a later change is discarded

- **WHEN** a guarded operation or mutation starts after an update availability check began and the check then completes
- **THEN** the session MUST NOT report that check's result

### Requirement: Resizable panes

The sidebar and the inspector SHALL each have a resize handle that is a focusable, named control. Dragging a handle with a pointer, or pressing the arrow keys, Home, or End while it has focus, SHALL change that pane's width, clamped to the pane's minimum and maximum. Resizing SHALL NOT issue a local API request.

#### Scenario: Pointer drag resizes and clamps a pane

- **WHEN** the user drags the sidebar or inspector handle within its range and then beyond its minimum or maximum
- **THEN** the pane width MUST follow the drag within the range
- **AND** the width MUST stop at the pane's minimum or maximum

#### Scenario: Keyboard resizes a pane from its handle

- **WHEN** a pane's resize handle has focus and the user presses the arrow keys, Home, or End
- **THEN** the pane width MUST change in the arrow's direction, or jump to the minimum or maximum
- **AND** the handle MUST expose the current, minimum, and maximum widths to assistive technology

### Requirement: Persisted pane widths

The GUI SHALL persist each pane width in GUI-local storage and restore it on the next launch. It SHALL use the pane's default width when the stored value is missing or malformed or storage is unavailable.

#### Scenario: Pane widths persist across relaunch

- **WHEN** the user resizes a pane and the GUI restarts
- **THEN** the pane MUST open at the width the user chose

#### Scenario: Missing or malformed stored pane width uses the default

- **WHEN** the stored width for a pane is missing, not a number, or storage is unavailable at launch
- **THEN** the pane MUST open at its default width

### Requirement: Plain-language resource action dialog

The resource action dialog SHALL have no header icon. Its primary text SHALL state in plain language what the action will do to the resource and where the resource will be available, without the words "config", "configuration", "lock", "lockfile", "harness", "acquisition", or "materialize". The technical plan preview SHALL sit inside a "Technical details" disclosure that is collapsed when the dialog opens.

#### Scenario: Resource action dialog uses plain language

- **WHEN** the user opens the install dialog for a resource
- **THEN** the dialog MUST have no header icon
- **AND** its primary text MUST name the resource and where it will be available without the words "config", "configuration", "lock", "lockfile", "harness", "acquisition", or "materialize"
- **AND** the plan preview MUST be inside a collapsed "Technical details" disclosure

### Requirement: Resource action progress spinner
The resource action dialog SHALL show a spinner and a progress cursor while its plan is being prepared or its confirmed action is in flight, and SHALL hide the spinner when the request succeeds or fails. Disabled buttons SHALL NOT use a pointer cursor.

#### Scenario: Spinner shows only while the action is in flight
- **WHEN** the user confirms an install and the request is in flight, and the request then succeeds or fails
- **THEN** the dialog MUST show a spinner and a progress cursor while the request is in flight
- **AND** the spinner MUST be hidden after the request succeeds or fails
- **AND** disabled buttons MUST NOT have a pointer cursor

### Requirement: Grouped subpath sources

In the sidebar and in Settings → Sources, sources in the same layer (user or organization) that share a kind and location SHALL render under one parent entry when two or more of them exist, indented beneath it and each showing its subpath. A source alone at its kind and location SHALL render as a single entry without a parent. Grouping SHALL NOT change authored configuration.

#### Scenario: Sources sharing a location are grouped

- **WHEN** the configuration declares two Git sources with the same location and different subpaths, and one other source
- **THEN** the sidebar and Settings → Sources MUST show one parent entry with the two sources indented beneath it, each showing its subpath
- **AND** the other source MUST render as a single entry without a parent

### Requirement: Foldable source groups

A source group parent SHALL be a named control exposing its expanded state that folds and unfolds its sources by pointer and by keyboard. Groups SHALL start unfolded, and folds SHALL be session-only and kept separately for the sidebar and Settings → Sources.

#### Scenario: Group folds by pointer and keyboard

- **WHEN** the user clicks a group parent, then focuses it and presses Enter or Space
- **THEN** the click MUST fold the group and hide its sources, the key press MUST unfold it again, and the parent's expanded state MUST match each time

### Requirement: Sidebar sources open their Settings entry

A named Manage source action for each sidebar source SHALL open Settings on the Sources tab with that source scrolled into view, focused, and visibly highlighted. When the source is inside a folded group in Settings, the group SHALL unfold; when an active source search hides it, the search SHALL clear. The sidebar add control SHALL open the Add source modal and SHALL NOT open Settings.

#### Scenario: Selecting a sidebar source reveals it in Settings

- **WHEN** the user activates Manage source for a sidebar source
- **THEN** Settings MUST open on the Sources tab with that source's entry in view, focused, and highlighted

#### Scenario: Revealing a source unfolds its folded group

- **WHEN** the source's group is folded in Settings and the user activates Manage source for that source
- **THEN** the group MUST unfold and the source's entry MUST be in view and highlighted

#### Scenario: Sidebar add control focuses the Add source form

- **WHEN** the user activates the sidebar add control next to Sources
- **THEN** the Add source modal MUST open with focus in its Source location field
- **AND** Settings MUST NOT open

### Requirement: Source search in Settings

Settings → Sources SHALL offer a search field when more than six sources are configured across the user and organization layers. Below that count, the search field SHALL NOT be shown and every source SHALL be listed. The search field SHALL filter user and organization sources to those whose label, location, or subpath contains the query, ignoring case. A group SHALL stay while any of its sources matches and SHALL show only matching sources. When no source matches, Settings → Sources SHALL show an empty state naming the query. Clearing the field SHALL restore the full list. Searching SHALL NOT issue a local API request.

#### Scenario: Search filters sources case-insensitively

- **WHEN** the user types a query that matches one source's location in a different letter case
- **THEN** only that source MUST remain listed

#### Scenario: No matching source shows an empty state

- **WHEN** the user types a query that matches no source
- **THEN** Settings → Sources MUST show an empty state naming the query and no source entries

#### Scenario: Clearing the search restores the list

- **WHEN** a query is active and the user clears the search field
- **THEN** every source MUST be listed again

#### Scenario: Source search appears above six sources

- **WHEN** Settings → Sources has six or fewer configured sources
- **THEN** the search field MUST NOT be shown and every source MUST be listed
- **WHEN** Settings → Sources has more than six configured sources
- **THEN** the search field MUST be shown

### Requirement: Conditional resource confirmation
The GUI SHALL prepare every inspector resource action through its existing guarded plan flow. Install and Restore SHALL confirm a current plan immediately without a dialog when risk acceptance is not required. Uninstall and Exclude SHALL always open the dialog. A plan preparation failure SHALL open the dialog with its error and Retry plan. The installed resource SHALL retain the existing status-group selection behavior.

#### Scenario: Plain install and restore skip the dialog
- **WHEN** the user activates Install or Restore and its current plan needs no risk acceptance
- **THEN** the GUI SHALL confirm the plan without opening a dialog and write the selection through the existing action endpoint
- **AND** the action button SHALL show a busy state with a progress cursor during planning and submission

#### Scenario: Risk and preparation failure keep the dialog
- **WHEN** an Install plan requires Marketplace risk acceptance or preparing an Install or Restore plan fails
- **THEN** the GUI SHALL open the dialog with the unchecked risk acknowledgement or the error and Retry plan respectively
- **AND** no action SHALL be submitted before risk acceptance or a successful retry

#### Scenario: Remove and exclude keep confirmation
- **WHEN** the user activates Uninstall or Exclude
- **THEN** the GUI SHALL open its confirmation dialog and SHALL NOT submit the action until confirmation

### Requirement: Shared modal header alignment
Every non-bare GUI modal SHALL put its title and close button on the same row with the same vertical center in light and dark themes.

#### Scenario: Modal title and close align in both themes
- **WHEN** a non-bare modal is displayed in light or dark theme
- **THEN** its title and close button SHALL share a row and vertical center

### Requirement: Plain-language GUI progress
GUI progress toast titles SHALL end with an ellipsis and name the running action. Resource titles SHALL name the resource display name. Progress detail SHALL show only an observed phase, never the generic "Working…". Resource planning and submission SHALL read "Checking <displayName>…" and the action's progressive verb followed by the display name and an ellipsis. Notifications, progress toasts and resource dialog text SHALL NOT contain "mutation" or "resource action".

#### Scenario: Progress names the action without invented phases
- **WHEN** an operation runs with no observed phase and then reports a real phase
- **THEN** its progress title SHALL end with "…", naming the resource for a resource action, and its detail SHALL be absent until the real phase is reported
- **AND** resource planning and submission SHALL use the named Checking and progressive-verb messages, without "mutation", "resource action" or "Working…"

### Requirement: Shared paging for empty-query Marketplace discovery

The GUI SHALL use the shared Marketplace pager and catalog cache for its existing empty-query discovery. Accepted results SHALL become available progressively. A later-page failure SHALL leave accepted results usable, mark discovery incomplete, and SHALL NOT write a complete catalog cache entry for the failed load. Existing endpoint policy and request-generation checks SHALL apply to all pages.

#### Scenario: Empty-query discovery receives multiple Marketplace pages

- **WHEN** the existing GUI discovery runs without a search query against an allowed catalog with more than one page and a later page is delayed
- **THEN** the first page MUST be available before the later page finishes and the later resources MUST become available without entering a search query

#### Scenario: A failed later page leaves empty-query discovery incomplete

- **WHEN** a later page fails after an allowed Marketplace has returned results for an empty-query discovery request
- **THEN** the GUI MUST retain the received results and show the catalog as incomplete, and a new load MUST NOT treat the failed partial result as a complete cached catalog

### Requirement: Browse resources by source

The GUI SHALL let the user filter Resources in place by one configured source at a time, by pointer or keyboard. It SHALL name the active source and provide a clear control. The filter SHALL constrain both browse and search results without changing session-wide counters, grouping options, or stored configuration. Clearing it SHALL retain any current query.

#### Scenario: Source selection filters resources and clears in place

- **WHEN** the user activates a source in a mixed-source workspace, then clears the source filter with no search query
- **THEN** only resources attributed to that source MUST be shown while the filter is active, it MUST be named and clearable, no Settings dialog MUST open, and clearing MUST restore all resources

#### Scenario: Clearing the source retains the current search

- **WHEN** the user clears the active source filter while a search query is active
- **THEN** the query MUST remain active and its results MUST no longer be limited to that source

#### Scenario: Empty or unavailable source cannot reveal unrelated rows

- **WHEN** the user selects a source that has no attributable resources after loading settles
- **THEN** the GUI MUST retain the active source and its clear control and show an empty view instead of unrelated rows

### Requirement: Progressive Marketplace browse inventory

For eligible Marketplace endpoints the GUI SHALL begin cached-first browse on validated startup configuration and load all pages in the background, independent of search. Browse SHALL obey existing endpoint policy and configuration generation. Browse and search SHALL NOT write authored configuration, acquisition locks, or materialized resources.

#### Scenario: Later Marketplace pages are browsable during and after search

- **WHEN** validated startup configuration declares a Marketplace catalog that takes multiple pages and the user starts and clears a search while a later page is pending with its source filter active
- **THEN** received browse rows MUST be usable before the later page, search MUST show only results matching the query and source, and clearing MUST restore the active source's browse rows including later rows as they are received without a resource-name query

#### Scenario: Later Marketplace page failure leaves an honest partial catalog

- **WHEN** an allowed Marketplace returns an initial page and a later page fails
- **THEN** the GUI MUST retain received rows and only nonduplicate eligible cached fallback, indicate incomplete discovery in Diagnostics independently of search, and MUST NOT treat the partial result as a complete cache on a subsequent launch

#### Scenario: Superseded Marketplace browse cannot replace current results

- **WHEN** the GUI explicitly refreshes or accepts changed endpoint configuration while a browse response is delayed, or quits with a page pending
- **THEN** explicit refresh MUST start fresh browse, obsolete responses MUST NOT replace current results, denied endpoints MUST NOT be contacted, and quitting MUST cancel the outstanding browse

### Requirement: Stackable workspace facets

Resources SHALL support one kind and one status facet at a time, intersected with source and search. Kind and status SHALL be independently clearable; the sidebar Resources entry SHALL show Resources and clear kind, status and source but retain search. Facet changes SHALL NOT change persisted configuration, grouping preferences or session-wide counters. Needs attention SHALL select stale, broken and malformed rows; Required by org SHALL select rows marked required.

#### Scenario: Workspace facets intersect and clear independently

- **WHEN** a user combines a source, kind or status and a search
- **THEN** only their intersection MUST be shown, clearing one MUST preserve the others, and the Resources entry MUST reset the facets without clearing search.

### Requirement: Context actions for a browsed source

While browsing a current source in Resources, the workspace SHALL show its projected kind, sanitized location and any declared ref/subpath. Source problems SHALL count attributable stale, broken or malformed rows, not unassociated global diagnostics. The source actions SHALL copy the projected location, open only safe absolute HTTP(S) locations in an external browser, and offer removal only for editable user sources via the existing Settings confirmation and operation.

#### Scenario: Source header exposes attributable problems and safe actions

- **WHEN** a source is selected
- **THEN** the source header MUST show available location metadata, any problems count MUST represent only attributable rows and allow filtering to Needs attention, the location MUST be copyable, and only eligible web locations MUST be openable.

#### Scenario: Source shortcut preserves removal confirmation and scope

- **WHEN** a user invokes Remove source from a browsed editable user source
- **THEN** Settings MUST show confirmation for that same source and MUST NOT mutate until explicitly confirmed; organization sources MUST NOT offer removal.

### Requirement: Consolidated sidebar navigation

The sidebar SHALL offer each navigation control once: a Resources entry, Needs attention and Required by org status filters, a Kind filter list, and Diagnostics with its count. Each filter entry SHALL show how many rows within the active source it matches, ignoring search and the other facets. The sidebar SHALL NOT offer a search or pending-sync entry; the toolbar, Command-K, the Sync action, and the status bar carry them.

#### Scenario: Sidebar offers each navigation control once

- **WHEN** the workspace shows rows of several kinds, including attention and organization-required rows, under each grouping
- **THEN** the sidebar MUST show one Resources entry, the Needs attention and Required by org entries, one entry per kind, and the Diagnostics entry, each filter entry with its row count
- **AND** it MUST NOT show a search entry, a pending-sync entry, or a second kind or status control

### Requirement: Plain sync and update counts

The Sync action and the status bar SHALL show the pending-sync count as a plain number without a `~` or other prefix, and the status bar SHALL read "<N> pending sync". The Update action's available-update count SHALL use the same neutral tone as the Sync count and SHALL NOT use the signal color.

#### Scenario: Counts render as plain neutral numbers

- **WHEN** one resource is pending sync and an update availability check reports two resources
- **THEN** the Sync action MUST show "1" and the status bar "1 pending sync", neither with a `~`
- **AND** the Update action MUST show "2" in the neutral count tone rather than the signal color

### Requirement: Uninstall resource action

The GUI SHALL name the action that deselects an installed resource Uninstall: inspector control and dialog title "Uninstall resource", confirm control "Confirm uninstall", dialog text beginning "Uninstall <displayName>", and progress "Uninstalling <displayName>…". Every inspector resource action, including Exclude and Open resource, SHALL be a visibly labeled text button, never only a trash or delete icon.

#### Scenario: Installed resource offers a labeled Uninstall

- **WHEN** the user selects an installed resource that the user can deselect and activates its inspector action
- **THEN** the inspector MUST show a text button labeled Uninstall with the accessible name "Uninstall resource" and no trash icon
- **AND** the dialog MUST be titled "Uninstall resource", its text MUST begin "Uninstall <displayName>", and its confirm control MUST be "Confirm uninstall"

### Requirement: Sidebar Marketplace endpoint labels

A sidebar Marketplace source SHALL be labeled by its endpoint host, followed by its port when one is declared and by its last path segment when present, regardless of its configured source name or whether that name is generic. The full location SHALL stay available in the row's tooltip and accessible name, and the tooltip text SHALL have at least 4.5:1 contrast against its background in the light and dark themes.

#### Scenario: Marketplace source shows its endpoint regardless of name

- **WHEN** a Marketplace source is declared under any name, including a generic `marketplace` or `marketplace-<n>` name, in any configuration layer
- **THEN** the sidebar row and the source browse header MUST show the endpoint host

#### Scenario: Source tooltip is readable in both themes

- **WHEN** the user hovers over or focuses a sidebar source row in the light or dark theme
- **THEN** a tooltip MUST show the source's full location with at least 4.5:1 contrast against its background

### Requirement: Clear all resource filters

While any source, kind, or status filter is active, the filter bar above the resource list SHALL offer a Clear filters control in addition to each filter's own clear control. Activating it SHALL remove every active filter at once and return to the unfiltered resource list.

#### Scenario: Clear filters removes every active filter

- **WHEN** the user has a kind filter and a status filter active and activates Clear filters
- **THEN** both filters MUST be removed, the filter bar MUST disappear, and the resource list MUST show all resources

### Requirement: Sync and update feedback starts at the click

When the user starts Sync or Update, the GUI SHALL show the action's progress toast and a busy indicator on the pressed toolbar button from the moment the request is sent until the operation settles or fails to start, including before the session reports the running operation.

#### Scenario: Update shows feedback before the operation is reported

- **WHEN** the user presses Update and the action request has not yet returned and no snapshot reports the operation
- **THEN** the progress toast MUST read "Updating…" and the Update button MUST show a busy indicator
- **AND** both MUST disappear when the operation settles

#### Scenario: Failed start clears the feedback

- **WHEN** the user presses Sync and the action request fails or is refused as busy
- **THEN** the progress toast and the Sync button's busy indicator MUST disappear

### Requirement: Formatted Markdown in resource inspection

Resource inspection SHALL show a selected Markdown file formatted by default, with leading frontmatter shown verbatim above the formatted body, and SHALL offer a Source view of the unmodified file. Formatting SHALL NOT execute or render raw HTML, SHALL NOT load images, and SHALL NOT navigate the application window; only http and https links SHALL be activatable, and they SHALL open in the system browser.

#### Scenario: Markdown file opens formatted with a Source view

- **WHEN** the user previews a Markdown file with frontmatter, headings, emphasis, and code
- **THEN** the body MUST be shown formatted with the frontmatter verbatim above it
- **AND** choosing Source MUST show the unmodified file text

#### Scenario: Untrusted Markdown stays inert

- **WHEN** a previewed Markdown file contains raw HTML, an image, and links with http, javascript, and file schemes
- **THEN** the raw HTML MUST appear as text, no image MUST be requested, only the http link MUST be activatable, and activating it MUST open the system browser without navigating the application window

### Requirement: Dialogs clear the macOS window controls

On macOS, every GUI dialog SHALL be placed below the window's close, minimize, and zoom controls, and resource inspection SHALL offer a single close control in its header.

#### Scenario: Resource inspection clears the window controls

- **WHEN** resource inspection opens on macOS
- **THEN** the dialog's top edge MUST be at least 52 px below the top of the window
- **AND** the dialog MUST NOT show a footer close button

### Requirement: Named local source labels

A sidebar directory or Git source with a non-empty configured name SHALL be labeled by that name in the sidebar and the source browse header. A directory or Git source without a configured name SHALL keep its path label: the last two path segments for a directory, and the host and repository name for a Git source. The full location SHALL stay available in the row's tooltip and accessible name.

#### Scenario: Named local source shows its configured name

- **WHEN** a directory or Git source is declared with a non-empty name
- **THEN** the sidebar row and the source browse header MUST show that name
- **AND** the row's tooltip and accessible name MUST still give the full location

#### Scenario: Unnamed local source keeps its path label

- **WHEN** a directory or Git source is declared without a name
- **THEN** the sidebar row MUST show its path label, the last two path segments for a directory or the host and repository name for a Git source

### Requirement: Settings source rows lead with the name

A Settings → Sources user source row SHALL show its configured name as the primary line when the name is non-empty, and its location as the secondary line. A source without a configured name SHALL show its location as the primary line. Kind tags SHALL read "Directory", "Git", "Marketplace", and "Organization" in sentence case.

#### Scenario: Settings source rows lead with the name

- **WHEN** a user source with a non-empty name is listed in Settings → Sources
- **THEN** the row MUST show the name as its primary line and the location as its secondary line
- **AND** the kind tag MUST read in sentence case, for example "Directory"

### Requirement: Source row remove control on hover and focus

A Settings → Sources user source row SHALL show its remove control only while the row is hovered or has keyboard focus within it. The control SHALL remain in the document and reachable by keyboard at all times.

#### Scenario: Source row remove stays reachable on hover and focus

- **WHEN** a user source row is not hovered and has no focus within it
- **THEN** its remove control MUST be visually hidden
- **AND** the control MUST remain focusable by keyboard

### Requirement: Sidebar Groups section folds

The sidebar Groups section heading SHALL be a disclosure control that exposes its expanded state and folds and unfolds its group entries by pointer and by keyboard. The Groups section SHALL start expanded when the window is 720 px tall or taller and collapsed when it is shorter. A collapsed Groups section SHALL keep its heading and its group entries in the document.

#### Scenario: Sidebar Groups start collapsed in short windows

- **WHEN** the window is shorter than 720 px and the sidebar shows groups
- **THEN** the Groups heading MUST expose itself as collapsed and its group entries MUST be hidden
- **AND** activating the Groups heading MUST expand the group entries

### Requirement: Resource rows show plain kind, scope, and harness labels

A resource row SHALL show the kind as its singular display name: Skill, Command, Subagent, Hook, MCP server, Collection, or Rule. A row whose scope is organization, project, or local SHALL show the scope tag Org, Project, or Local. A row with a registry-level harness override SHALL show an outlined tag reading "Only" followed by its harness names. Facet and section titles SHALL keep their plural names.

#### Scenario: Resource rows show plain kind, scope, and harness labels

- **WHEN** a resource row has the MCP server kind, organization scope, and a harness override for two harnesses
- **THEN** the row MUST show "MCP server" as its kind, "Org" as its scope tag, and an outlined "Only" tag listing the two harnesses

### Requirement: Status bar keyboard hints appear on keyboard use

The status bar SHALL NOT show its keyboard hints until the user presses an arrow key, Enter, or Tab in the session. Once shown, the hints SHALL stay visible for the rest of the session. Pointer activity alone SHALL NOT show the hints.

#### Scenario: Keyboard hints appear after first keyboard navigation

- **WHEN** the user has only used the pointer in the session
- **THEN** the status bar MUST NOT show the keyboard hints
- **WHEN** the user then presses an arrow key, Enter, or Tab
- **THEN** the status bar MUST show the keyboard hints and keep them visible for the rest of the session

### Requirement: Source identity labels match the sidebar

When a resource row belongs to a configured source, the source filter chip, the source browse header title, and the inspector's Registry value SHALL show the same label as that source's sidebar row. The source browse header SHALL show its location shortened to the last two path segments, with the full location in its title tooltip.

#### Scenario: Source identity labels match the sidebar

- **WHEN** a resource row belongs to a configured source named "Team" and the user views the row in the inspector
- **THEN** the inspector's Registry value MUST show "Team"
- **AND** the source browse header title for that source MUST show "Team"

### Requirement: Add source modal

Adding a source SHALL happen in an "Add source" modal that reuses the shared source form with the Directory registry, Git registry, and Marketplace endpoint kinds. The modal SHALL open from the sidebar add control, from the empty-workspace "Add a source" action, and from the Add source button in Settings → Sources. When opened from Settings, Settings SHALL stay open beneath the modal and SHALL regain focus when the modal closes. Settings → Sources SHALL NOT contain an inline add form.

While the add operation is pending, the modal SHALL stay open, its primary button SHALL read "Adding…" and be disabled, and the modal SHALL NOT be dismissible. The modal SHALL close only when the operation settles without an add-source mutation failure. When the operation settles with an add-source mutation failure, the modal SHALL stay open, show that failure's diagnostics inline below the form, and keep the submitted draft.

Settings SHALL NOT repeat a mutation error that belongs to the add operation shown in the modal. Mutation errors from other operations SHALL keep their current place at the top of Settings.

#### Scenario: Add source modal opens from the sidebar plus

- **WHEN** the user activates the sidebar "+" next to Sources
- **THEN** the Add source modal MUST open offering the Directory registry, Git registry, and Marketplace endpoint kinds
- **AND** Settings MUST NOT open

#### Scenario: Add source modal stays open while the add is pending

- **WHEN** the user submits a valid source and the add operation has been accepted but has not settled
- **THEN** the modal MUST stay open with its primary button reading "Adding…" and disabled
- **AND** the modal MUST NOT close on Escape or the close control

#### Scenario: Add source modal closes when the add settles successfully

- **WHEN** the add operation settles without an add-source mutation failure
- **THEN** the modal MUST close
- **AND** the new source MUST appear in the user source list

#### Scenario: Add source modal stays open on a failed add

- **WHEN** the add operation settles with an add-source mutation failure
- **THEN** the modal MUST stay open and show that failure's diagnostics once below the form
- **AND** the submitted kind and location MUST remain in the form

#### Scenario: Settings does not repeat an add failure shown in the modal

- **WHEN** an add-source failure is shown in the Add source modal opened from Settings
- **THEN** Settings MUST NOT show that failure at its top

#### Scenario: Settings keeps other operations' errors at its top

- **WHEN** a mutation error from an operation other than the open add is in the diagnostics while the modal is open
- **THEN** Settings MUST show that error at its top, as before

### Requirement: Add source keyboard submission and cancellation

The Add source dialog SHALL allow Enter in a text input to submit a valid form. Enter with invalid input SHALL NOT submit. Submitting a Git or directory source SHALL request its preview; submitting a Marketplace source SHALL send the add request. The Cancel button SHALL close the dialog without submitting and SHALL be unavailable while an add is pending.

#### Scenario: Cancel and Enter in Add source

- **WHEN** the user selects Cancel, or presses Enter in a text input while the form is invalid
- **THEN** no preview or add request MUST be sent
- **AND** Cancel MUST close the dialog
- **WHEN** the user presses Enter in a text input with a valid directory source
- **THEN** the preview MUST be requested and shown without sending an add request
- **AND** confirming the preview MUST send the add request

### Requirement: Add source preview step

The Add source dialog SHALL show a preview of a Git or directory source before adding it: the number of resources, the ref and commit that were read for a Git source, and each resource with its kind, name, and description. A resource that cannot be read SHALL be listed with its problem. The preview SHALL offer Back, which returns to the form with its values kept, and Add source, which adds a Git source at the previewed ref. A source that cannot be loaded SHALL keep the form, with a plain-language summary and the original error text available under Details.

#### Scenario: Add source previews a Git source before adding

- **WHEN** the user previews a Git source without a ref
- **THEN** the dialog MUST show the resource count, the short commit, the resolved branch, and the resources found
- **AND** a resource that cannot be read MUST be listed with its problem and excluded from the count
- **AND** Add source MUST send the add request with the resolved branch as the ref

#### Scenario: Add source preview failure stays on the form

- **WHEN** the previewed source cannot be loaded
- **THEN** the form MUST stay with its values and no preview MUST be shown
- **AND** the dialog MUST show a plain-language summary with the original error text under Details
- **AND** no add request MUST be sent

### Requirement: Add source preview installs picked resources

Each readable resource in the Add source preview SHALL have a switch, off by default, and the preview SHALL offer one switch that turns all of them on or off. A resource that cannot be read SHALL have no switch. The confirm button SHALL read "Add source" when nothing is turned on and "Add source and install N" otherwise, and SHALL send the turned-on resources and the previewed commit with the add request.

#### Scenario: Add source preview installs the picked resources

- **WHEN** the user turns on resources in the preview and confirms
- **THEN** the add request MUST carry those resources and the previewed commit
- **AND** a resource that cannot be read MUST NOT offer a switch
- **AND** the confirm button MUST name how many resources will be installed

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

### Requirement: Prerequisite jumps dismiss the narrow inspector overlay

A successful prerequisite or dependent jump from the Details overlay SHALL dismiss the overlay before focusing the target Resource. A docked Details inspector SHALL remain open.

#### Scenario: Prerequisite jump dismisses the narrow inspector overlay

- **WHEN** a user activates a prerequisite jump in the narrow Details overlay
- **THEN** the overlay and its scrim MUST close
- **AND** the revealed target Resource row MUST be selected, focused, and in view
