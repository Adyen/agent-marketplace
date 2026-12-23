# marketplace-web-ui Specification

## Purpose
Defines the Marketplace web interface's persistent chrome and primary resource-detail actions.

## Requirements

### Requirement: Persistent Marketplace header
The Marketplace SHALL keep its primary header visible at the top of the viewport while users scroll, without removing the header from normal document flow.

#### Scenario: Header remains visible while scrolling
- **WHEN** a user scrolls a Marketplace page at a desktop or mobile viewport size
- **THEN** the primary header remains aligned with the top of the viewport

### Requirement: Marketplace footer identity
The Marketplace SHALL show its running version, documentation link, and Adyen attribution in the page footer.

#### Scenario: Footer identifies the running Marketplace
- **WHEN** a user views the Marketplace homepage
- **THEN** the footer shows the running version, Docs link, and Adyen attribution

### Requirement: Resource installation presentation
The Marketplace SHALL present compact revision metadata and actionable installation controls for installable resources. The header metadata row SHALL show revision identity and SHALL NOT show the scan date, which remains available in Security details. The revision copy action SHALL copy the full digest, and command copying SHALL exclude the decorative prompt.

#### Scenario: Installable resource exposes compact actions
- **WHEN** a user views an installable resource
- **THEN** revision identity, setup documentation, command, and copy actions are available, and the scan date is available in Security details rather than the header metadata row
- **AND** copy actions use the full revision and command values

### Requirement: Compact unavailable installation notice
When installation is unavailable, the Marketplace SHALL replace setup and command controls and duplicate warnings with one concise reason-specific notice. A security-policy notice SHALL offer an action that activates Security details.

#### Scenario: Policy-blocked resource links to security details
- **WHEN** a resource cannot be installed because of the Marketplace security policy
- **THEN** one Not available notice explains the reason without setup, command, copy, or duplicate warning controls
- **AND** activating View security details selects and displays the Security tab

#### Scenario: Other unavailable reasons remain concise
- **WHEN** a resource is revoked or otherwise unavailable for installation
- **THEN** one Not available notice gives the applicable concise reason without setup, command, copy, duplicate warning controls, or a security-details action

### Requirement: Shared browser brand identity
The Landing, Docs, and Marketplace surfaces SHALL use the approved Adyen
variable Sans and Mono fonts and shared Agent Marketplace brand palette through
surface-owned semantic adapters. Their primary navigation SHALL present the
supplied logo at one stable size and optical alignment. Public Marketplace
navigation, browse content, and footer SHALL use the same responsive maximum
width and outer gutters as Landing and Docs. Marketplace availability, warning,
error, control, and inspection semantics SHALL remain distinct.

#### Scenario: Browser surfaces present accessible adaptive branding
- **WHEN** a user visits Landing, Docs, or Marketplace in light or dark appearance
- **THEN** every surface uses the approved fonts and shared brand palette
- **AND** each surface retains its framework-specific semantic adapter
- **AND** Marketplace browse content shares the Landing/Docs left and right edges
- **AND** the accessible logo and existing destinations remain unchanged

### Requirement: Resource source origin link
When a resource revision reports source provenance, the detail page header SHALL show the source repository and resource path as its first metadata item, linked to the original resource in a new tab. For GitHub, GitLab, and bitbucket.org hosts the link SHALL address the resource file at the exact occurrence commit; for other hosts it SHALL address the repository. When no source provenance is reported, the header SHALL omit the source item.

#### Scenario: Forge-hosted source links to the pinned resource file
- **WHEN** a user views a resource whose source repository is hosted on GitHub, GitLab, or bitbucket.org
- **THEN** the first header metadata item names the repository and path and opens the resource file at the occurrence commit in a new tab

#### Scenario: Other-host source links to the repository
- **WHEN** a user views a resource whose source repository is hosted elsewhere
- **THEN** the source item links to the repository URL without a `.git` suffix and still shows the resource path

#### Scenario: Resource without source provenance omits the origin
- **WHEN** a user views a resource that reports no source provenance
- **THEN** the header shows no source item

### Requirement: Marketplace header navigation

The Marketplace primary header SHALL use its accessible logo link as the Marketplace home action without also showing a `Marketplace` text link. It SHALL provide a visibly marked Docs link that bypasses Nuxt routing and opens in a separate browser tab with opener isolation. Documentation links in the header, catalog footer, and CLI setup action SHALL resolve to `https://agent-marketplace.io/docs` by default. With the runtime boolean `NUXT_PUBLIC_DOCS_ENABLED=true`, they SHALL instead resolve to origin-root `/docs/`, including when the web interface uses a non-root base path. An explicit false value SHALL retain public documentation.

#### Scenario: Marketplace header offers non-redundant external documentation navigation

- **WHEN** a user views the Marketplace primary header with local documentation omitted or false
- **THEN** the logo remains a Marketplace home link and no `Marketplace` text link is shown
- **AND** the Docs link has a visible external-link marker, resolves to `https://agent-marketplace.io/docs`, opens in a new tab, and prevents the opened page from accessing its opener
- **AND** catalog footer and CLI setup documentation links resolve to that same public documentation

#### Scenario: Marketplace links to locally hosted documentation when enabled

- **WHEN** local documentation is enabled and a user follows a Marketplace documentation link
- **THEN** the header, catalog footer, and CLI setup action MUST link to origin-root `/docs/` rather than public documentation or a path beneath the web-interface base
- **AND** primary-header documentation navigation MUST open the local documentation in a new tab with opener isolation

### Requirement: Shared slash brand motif
Landing and Marketplace SHALL reuse a logo-green `#00D16A` slash mark at
approved structural brand locations. Every mark SHALL retain the angle of the
slash in the shared horizontal logo. Landing SHALL show the motif before every
section eyebrow but SHALL NOT show it before the hero secondary line.
Marketplace SHALL show it before the instance title, between registry and
resource names in result rows, and before skill or command detail titles.
Resource rows SHALL retain their leading `type · registry / name` arrangement,
with the linked coordinate accessible as `registry/name`. Filters, Resources,
and other detail-title kinds SHALL remain unprefixed. Decorative prefix slashes
MUST be hidden from the accessibility tree.

#### Scenario: Browser surfaces carry the approved slash motif
- **WHEN** a user visits Landing or the Marketplace catalog
- **THEN** approved structural labels and the Marketplace instance title show the shared green slash
- **AND** Filters and Resources remain unprefixed
- **AND** accessible heading and label names remain unchanged

#### Scenario: Resource row highlights its meaningful coordinate separator
- **WHEN** the Marketplace displays a resource result row
- **THEN** resource type, registry, separator, and resource name remain on the leading line
- **AND** the resource name is primary while type and registry use regular muted styling
- **AND** the linked coordinate remains accessible as `registry/name` and retains its route
- **AND** hovering the linked coordinate shows one continuous straight underline

#### Scenario: Skill and command detail titles use the slash motif
- **WHEN** a user views a skill or command detail page
- **THEN** the visible title is prefixed by the shared slash mark
- **AND** the accessible heading name remains the resource name without the slash

#### Scenario: Other resource detail titles remain unprefixed
- **WHEN** a user views a detail page for any other resource kind
- **THEN** its visible and accessible title remains the unprefixed resource name

### Requirement: Public Landing visual hierarchy
Landing SHALL use the shared public-site typography, palette, spacing, and
geometry roles while preserving its existing section order, destinations,
product content, and controls. The hero SHALL keep its text and product-preview
arrangement on wide screens and stack responsively on narrower screens. Its two
headline phrases SHALL use the same size and weight with primary and muted
tones. Landing surfaces SHALL remain flat without decorative background grids,
glows, ornamental gradients, or drop shadows.

#### Scenario: Landing presents the shared flat visual system
- **WHEN** a user visits Landing in light or dark appearance
- **THEN** the hero uses the shared public-site type roles with equal-sized primary and muted headline phrases
- **AND** its page and product surfaces use the shared flat palette without decorative grids, glows, ornamental gradients, or drop shadows
- **AND** the existing sections, destinations, product content, and controls remain available

### Requirement: Landing motion remains accessible and resilient
Landing SHALL animate the hero once on page entry and decode section eyebrow
labels once when they first become visible. Real content MUST remain in the DOM
and accessible throughout; decorative duplicate or noise text MUST be hidden
from assistive technology. A live reduced-motion preference SHALL show final
content without arrival, label-roll, decode, or travelling-indicator movement
while preserving copy, selection, and keyboard functionality.

#### Scenario: Reduced motion preserves final Landing content and controls
- **WHEN** a user visits Landing with reduced motion enabled
- **THEN** hero and eyebrow content is immediately visible without displacement or decoding noise
- **AND** action, copy, and tab controls remain functional without movement

### Requirement: Command copying reports truthful feedback
After a Landing command is successfully copied, its control SHALL show
`Copied`, use the success fill, announce success politely, and restore `Copy`
after the feedback interval. A rejected clipboard write MUST NOT show success.
The copied command bytes MUST remain unchanged, and pending feedback work MUST
be cancelled when the component unmounts.

#### Scenario: Successful command copy is visible and announced
- **WHEN** a user activates Copy and the clipboard write succeeds
- **THEN** the control shows `Copied` with success presentation and a polite success announcement
- **AND** the clipboard receives the exact displayed command

### Requirement: Harness tabs provide one accessible selection model
Landing harness tabs SHALL expose tab and tabpanel relationships, one roving
tab stop, and automatic selection with wrapping Left, Right, Up, and Down arrow
navigation plus Home and End. A single decorative indicator MAY follow the
selected tab but MUST NOT create a second selection model.

#### Scenario: Harness tabs wrap keyboard selection
- **WHEN** a user navigates the harness tabs with arrows, Home, or End
- **THEN** focus and selection move together according to the wrapping tab order
- **AND** exactly one tab remains selected and keyboard-focusable

### Requirement: Landing harness order leads with its default
Landing SHALL keep Claude Code as the initially selected harness depiction and
place it first in the visible harness tab order. Reordering the depiction MUST
NOT change the supported harness set or capability data.

#### Scenario: Default harness leads the tab order
- **WHEN** a user reaches the Landing harness depiction
- **THEN** Claude Code is the first and selected harness tab
- **AND** every previously listed harness and its capability data remains present

### Requirement: Marketplace catalog remains an efficient index
The catalog SHALL preserve search, URL-backed kind and registry filters,
active filters, result status, incremental loading, resource actions, and
responsive filter disclosure. Wide layouts SHALL keep the filter rail and
result controls available while browsing. Narrow layouts SHALL contain long
content without page-level horizontal scrolling.

#### Scenario: Catalog remains usable across viewport sizes
- **WHEN** a user browses or filters Marketplace at narrow, medium, or wide widths
- **THEN** search, filters, result status, and available row actions remain reachable
- **AND** wide layouts retain the filter rail while narrow layouts disclose it on demand
- **AND** the page does not introduce horizontal overflow

### Requirement: Marketplace browse typography remains cohesive
The Marketplace browse page SHALL use Adyen Sans for page headings,
introduction copy, resource identity and description, filters, search, actions,
metadata, counts, and availability labels. Adyen Mono SHALL be reserved for
actual installation commands and code blocks. Shared roles SHALL define a
32/40px weight-600 page title, 16/24px weight-400 introduction, 22/28px
weight-600 Resources heading, 16/24px resource coordinate with a weight-600
name and weight-400 context, 14/20px description and controls, 14/20px
weight-500 buttons, 12/18px metadata and statuses, and 12/18px weight-600
filter headings. Labels SHALL use sentence case without added letter spacing.

#### Scenario: Browse roles use the approved hierarchy
- **WHEN** a user browses resources in either appearance at wide or narrow widths
- **THEN** every browse role uses its shared Sans typography token
- **AND** the unchanged top-line identity emphasizes the resource name by weight and color
- **AND** descriptions remain less prominent than names
- **AND** long resource and registry names remain contained without page overflow
- **AND** installation-count placement, controls, and behavior remain unchanged

### Requirement: Public Marketplace record visual hierarchy
Public resource detail, exact revision, registry history, and public state
surfaces SHALL use the shared typography, spacing, focus, geometry, motion,
maximum width, and outer gutters. Record presentation SHALL remain flat and
information-dense while technical values and status meaning remain visually
distinct.

#### Scenario: Public routes use shared foundations without changing behavior
- **WHEN** a user visits a public Marketplace record or state route
- **THEN** the route uses the shared visual foundations and aligned content edge
- **AND** resource identity, status, provenance, and technical values remain readable
- **AND** existing controls, destinations, responsive behavior, and safe rendering remain available

### Requirement: Marketplace records preserve technical context
Resource and registry record surfaces SHALL preserve identity, source,
revision, installation, content, security, registry, and technical information
through a consistent public hierarchy. Loading, unavailable, empty, and error
states SHALL retain their status text and recovery actions.

#### Scenario: Record hierarchy preserves inspection and recovery
- **WHEN** a user views a loaded or non-success resource or registry route
- **THEN** applicable identity, status, technical context, and recovery actions remain available
- **AND** copy, tabs, installation, and long-content containment retain their behavior

### Requirement: Landing scope choices identify the user default
Landing SHALL present user, repository, and personal-local installation scopes
as one informational comparison panel with every scope's CLI value,
configuration path, reach, and version-control outcome visible. The comparison
MUST NOT expose a selection model. User scope SHALL be identified as the
default, and Landing SHALL show a valid user-scope example command.

#### Scenario: Scope comparison identifies the user default
- **WHEN** a user reaches the Landing scope comparison
- **THEN** all scope outcomes and corresponding CLI values are visible without a scope selector
- **AND** user scope is identified as the default
- **AND** the example command uses user scope without performing an installation

### Requirement: Catalog search keyboard shortcut

The Marketplace catalog SHALL focus its search input when the user presses `/` while focus is not in a text field, without inserting `/` into the query. The search input SHALL show a visible `/` keyboard hint and SHALL expose the shortcut to assistive technology. Pressing `/` while a text field, including the search input itself, has focus SHALL type the character normally.

#### Scenario: Slash focuses catalog search

- **WHEN** a user presses `/` on the Marketplace catalog while focus is outside any text field
- **THEN** the search input receives focus and its query remains unchanged
- **AND** the search input shows a `/` keyboard hint and declares `/` as its keyboard shortcut
- **AND** pressing `/` while the search input has focus types `/` into the query

### Requirement: Landing hero previews switch between Terminal and Web
Landing SHALL show two hero previews selected by a tab list above the product
preview: Terminal and Web. Terminal SHALL keep the existing TUI preview and be
selected on load. Web SHALL show a browser-framed depiction of the real
Marketplace catalog. The caption under the preview SHALL match the selected
tab. The hero tab list SHALL use the shared tab model: tab and tabpanel
relationships, one roving tab stop, and wrapping arrow, Home, and End selection.
The hero arrival animation SHALL be unchanged.

#### Scenario: Hero shows the Terminal preview by default
- **WHEN** a user loads Landing
- **THEN** the Terminal tab is selected and the existing TUI preview is visible
- **AND** the caption reads the Terminal preview caption

#### Scenario: Web tab shows the catalog with a matching caption
- **WHEN** a user selects the Web tab in the hero
- **THEN** a browser-framed image of the Marketplace catalog is visible in the preview
- **AND** the caption changes to the Web preview caption

#### Scenario: Hero tabs wrap keyboard selection
- **WHEN** a user navigates the hero tabs with arrows, Home, or End
- **THEN** focus and selection move together according to the wrapping tab order
- **AND** exactly one hero tab remains selected and keyboard-focusable

#### Scenario: Hero and harness tabs remain independent
- **WHEN** a user changes the hero tab selection and then the harness tab selection
- **THEN** each tab list keeps its own selected tab, roving tab stop, and ID prefix
- **AND** changing one list does not change the other

#### Scenario: Reduced motion switches hero tabs without transition
- **WHEN** a user with reduced motion enabled switches hero tabs
- **THEN** the selected preview and caption are shown immediately
- **AND** no travelling indicator or crossfade animates the change

### Requirement: Landing organizations depict the web UI in a browser frame
The "For organizations" section SHALL replace the terminal-framed Marketplace
mock with a flat browser frame that has a window header, an address bar showing
a neutral host, and no drop shadow. The frame SHALL contain a catalog image and
a resource detail image. The benefit cards and the Deployment guide link SHALL
remain.

#### Scenario: Browser frame shows catalog and resource detail
- **WHEN** a user views the "For organizations" section
- **THEN** a browser frame shows the catalog with mixed resource kinds, the Kind and Registry filters, and the "Copy install command" action
- **AND** the frame shows a resource detail image with a pinned revision digest and a clean Security result

#### Scenario: Browser frame avoids linking a live Marketplace
- **WHEN** the public site is built
- **THEN** the browser frame address bar shows a neutral host and not the Marketplace path
- **AND** no page links to, prefetches, or embeds a local `/marketplace/` route from the depiction

#### Scenario: Benefit cards and deployment guide remain
- **WHEN** a user views the "For organizations" section
- **THEN** the three benefit cards are present with their headings
- **AND** the Deployment guide link is present and targets the deployment guide

### Requirement: Landing web UI depictions follow the page appearance
Every web UI image on Landing SHALL have a light and a dark variant generated
from the real Marketplace app by one capture command. Exactly one variant SHALL
be visible for the page appearance, selected by VitePress's `.dark` class on
`html`, including after the appearance is toggled without reloading. Images
SHALL declare explicit dimensions, meaningful alternative text, and lazy
loading when below the fold. The hero Web depiction SHALL NOT delay the hero's
first render.

#### Scenario: Visible depiction follows the dark class
- **WHEN** a user toggles Landing between light and dark appearance without reloading
- **THEN** the visible image variant changes to match the appearance
- **AND** the hidden variant is not displayed

#### Scenario: Depictions declare dimensions alt text and lazy loading
- **WHEN** Landing HTML is inspected
- **THEN** each web UI image has explicit width and height, non-empty alternative text, and `loading="lazy"` when it is below the fold
- **AND** the hero Web depiction is not loaded before the Web tab is selected

#### Scenario: Regenerated depictions are reproducible
- **WHEN** the capture command runs twice on an unchanged tree
- **THEN** the second run produces no visible difference in the committed images
- **AND** every committed image is named by the capture manifest

### Requirement: Resource detail separates reports from Marketplace policy

The resource detail Security tab MUST show the Marketplace policy outcome separately from individually attributed tool reports. Each report MUST identify the tool, available version, findings, and known coverage status. The page MUST NOT turn an advisory score, recommendation, failure, or missing report into a Marketplace verdict.

#### Scenario: Readers can compare tool reports

- **WHEN** the resource detail contains built-in findings and a partial advisory report with findings
- **THEN** the Security tab MUST show each tool's findings under its own name, label the advisory report partial, and preserve the Marketplace policy outcome
- **AND** existing built-in source-range navigation MUST remain usable

#### Scenario: Legacy or unavailable SkillSpector reports are not shown as clean

- **WHEN** a skill's assessment has no SkillSpector result or records a failed attempt
- **THEN** the Security tab MUST retain the built-in report and distinguish the absence of a scan result from a failed scan
- **AND** neither state MUST be represented as no findings

#### Scenario: Non-skill resources retain their applicable analysis

- **WHEN** a reader opens the Security tab of a non-skill resource with only built-in findings
- **THEN** the tab MUST show its Marketplace analysis without claiming that SkillSpector analyzed it

### Requirement: Conditional prerequisite install note

When a resource is installable and declares at least one prerequisite, the installation panel SHALL add the note "Requires N resource(s). agent-marketplace selects them automatically when `requires.expand` is enabled." with the correct singular or plural noun. The copied install command SHALL remain unchanged. No note SHALL be shown when the resource declares no prerequisites or installation is unavailable.

#### Scenario: Installable resource with prerequisites shows the note

- **WHEN** an installable resource declares one prerequisite, or several
- **THEN** the installation panel MUST show the note with the singular or plural noun respectively
- **AND** the copied command MUST be unchanged

#### Scenario: No note without prerequisites or installation

- **WHEN** a resource declares no prerequisites, or installation is unavailable
- **THEN** no prerequisite note MUST be shown and the compact unavailable notice MUST remain unchanged

### Requirement: Host package pages present published evidence only
Marketplace browse and resource detail views for host target packages SHALL display only published package evidence—such as target profile revision, declared host version observations, named check scope, manual setup notes, prerequisites, and security assessment findings—and SHALL NEVER present local machine paths, local executable discovery, local verification outcomes, or functional readiness claims.

#### Scenario: Published host package detail omits local readiness claims
- **WHEN** a user views a published `herdr-app` package in the Marketplace web browse or detail UI
- **THEN** the page renders published target profile metadata, declared manual setup, prerequisites, and security assessment findings clearly labeled as published evidence
- **AND** the page contains no local target root path, local executable detection, local check status, or ready-to-run badge

#### Scenario: Unverified kind or assessment warning stays visible in Marketplace web UI
- **WHEN** a published host package has no configured host check (such as `herdr-app/theme`) or carries an assessment warning (such as an executable script finding)
- **THEN** the Marketplace web UI displays the unverified/not-configured check state and the published security finding without collapsing them into a passing status

### Requirement: Long resource relationship lists stay navigable

The latest resource page MUST NOT reject a valid prerequisite or dependent list because it exceeds the number of rows the page can render at once. A long list SHALL show one page of entries at a time, state the displayed range and total, and provide controls to reach every entry in response order. Paging one list MUST NOT change the other list or the prerequisite count in the installation note. Repeated prerequisite declarations MUST remain separate entries.

#### Scenario: Long relationship lists remain complete and reachable

- **WHEN** the latest detail response contains more valid prerequisites and dependents than fit on one page of each list
- **THEN** the page MUST render the first page of each list and state each displayed range and total
- **AND** the user MUST be able to page either list independently and reach its last entry
- **AND** the installation note, when shown, MUST count all prerequisite entries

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

### Requirement: Browse hosted plugins

The web catalog SHALL include advertised plugins in ordinary search and offer a Plugins filter. Plugin detail SHALL show the package description, version when available, registry, revision, bundled member kinds and names, and the existing installation or unavailability controls.

#### Scenario: Find a package without knowing its source layout

- **WHEN** a user searches for `golden-path`, filters to plugins and opens the matching package
- **THEN** the result MUST identify its plugin kind and detail MUST show the bundled skills, subagents, commands and hooks present in that revision
- **AND** the install command MUST select the package rather than an individual member or Git source

#### Scenario: Unavailable package

- **WHEN** the selected plugin revision is revoked or blocked by policy
- **THEN** the page MUST replace installation controls with the applicable unavailable notice
