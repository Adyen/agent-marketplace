# Desktop GUI design

This document describes the visual and interaction design of the desktop GUI
(`gui/`). It combines two sources:

- **Visual language**: the agent-marketplace landing design
  (`agent-marketplace-design.html`). It uses an ink-alpha surface scale, one
  green signal color, sentence-case labels with monospace reserved for
  identifiers, dot resource checks, and
  restrained motion.
- **Application shell**: the Codex desktop app. It has a fixed left sidebar and
  a foldable right inspector around a central work area, a compact toolbar with
  icon buttons and split buttons, and clean centered modals with a solid primary
  action at the right of the footer.

Behavior is defined in `openspec/specs/gui-*` and `session-*`. This document
covers presentation only. A restyle must not change what an action does, its
accessible name, or its keyboard path.

## Principles

1. **One surface per depth.** Panels are distinguished by a small change in
   tone, not by borders and shadows. The canvas, the sidebars, and raised
   elements each take one step on the ink-alpha scale.
2. **Tone before size.** Hierarchy comes from the primary, secondary, and
   tertiary ink tones. Font sizes change only at real title levels.
3. **Green is a signal, not decoration.** Green marks a state that is on,
   synced, or focused. It appears on checked resources, the synced status, the
   focus ring, and the selected tab. It is never used as a background fill
   for chrome.
4. **Mono for identifiers.** Resource names, kinds, scopes, registries, paths,
   counts, and keyboard hints use the mono face. Prose and controls use sans.
5. **Actions have visible controls.** Keyboard shortcuts speed up actions
   but do not replace visible, named controls. Refresh is the one exception:
   it uses `⌘R` without a visible button.

## Tokens

### Ownership

`design/README.md` requires each application to own an adapter and forbids
importing another application's adapter. `gui/src/style.css` currently
imports `web/app/assets/css/design-tokens.css`. Replace that import with a
GUI-owned adapter, `gui/src/design-tokens.css`. The adapter imports
`design/semantic-colors.css` directly and defines the GUI tokens below. Use
the shared `--am-color-status-*` roles for warning, danger, and info.

### Color

The design's ink-alpha scale. `--ink-rgb` is `17 17 17` in light mode and
`255 255 255` in dark mode.

| Token | Value | Use |
|---|---|---|
| `--gui-canvas` | light `#ffffff`, dark `#111111` | Main work area |
| `--gui-ink` | `rgb(var(--ink-rgb) / 1)` | Primary text, icons |
| `--gui-ink-2` | `/ .607` | Secondary text, labels |
| `--gui-ink-3` | `/ .48` | Tertiary text, placeholders, hints |
| `--gui-line` | `/ .178` | Hairlines, input borders |
| `--gui-s0100` | `/ .042` | Sidebars, inspector, modal fields |
| `--gui-s0200` | `/ .074` | Buttons, kbd, tags, dividers |
| `--gui-s0400` | `/ .145` | Button hover |
| `--gui-layer` | `/ .042` | Hover or selection overlay on any surface |
| `--gui-signal` | `#0abf53` | On, synced, focus ring, selected tab |
| `--gui-signal-ink` | light `--gui-ink`, dark `--gui-signal` | Status text that reads as "good" |
| `--gui-solid-bg` / `--gui-solid-ink` | light `#111`/`#fff`, dark `#fff`/`#111` | Primary button |

Diff-style additions and removals in previews use the shared ready and danger
status roles at 12% alpha for the line background.

### Typography

The Adyen Sans and Adyen Mono fonts are not shipped in this repository;
bundling them is deferred. Until then, following Codex, which uses the
platform font, use these stacks:

- `--gui-sans`: `-apple-system, BlinkMacSystemFont, "Inter", "Segoe UI", system-ui, sans-serif`
- `--gui-mono`: `ui-monospace, "SF Mono", "Geist Mono", Menlo, Consolas, monospace`

| Role | Size / weight | Notes |
|---|---|---|
| Base (`--x`) | 13px / 400, line height 1.38 | The desktop density used by Codex |
| Mono | 12px / 500, tabular numerals | Identifiers, paths, counts, and kbd |
| Label | Sans 12px / 500, sentence case, `--gui-ink-2` | Section headings ("Sources", "Kind", "Groups") and eyebrows |
| Pane title | 13px / 500 | Toolbar titles |
| Modal title | 20px / 600 | One per modal |

### Space, radius, motion

- Spacing steps: 4, 8, 12, 16, 24, 32 px. Toolbars are 44 px tall. Sidebar
  rows are 28 px tall. Resource rows are 32 px tall, the same as the design's
  `.resource`.
- Radius: 4 px for tags, kbd, and rows. 8 px for buttons, inputs, and nav
  items. 12 px for cards and preview panels. 20 px for modals.
- Motion uses one easing, `cubic-bezier(.2,.8,.2,1)`. Colors fade in 150 ms.
  The inspector overlay slides in 200 ms. Modals fade and rise 4 px in 200 ms.
  When `prefers-reduced-motion` is set, all of these are disabled.
- Focus: a 2 px `--gui-signal` outline at a 2 px offset, shown only with
  `:focus-visible`. Text inputs (`.gui-input`) instead take a `--gui-ink`
  border with a 1 px inset `--gui-ink` ring, so the ring cannot be clipped by
  a scrolling modal body.

### Theme

The theme follows the system setting by default. Settings → Appearance offers
System, Light, and Dark. An explicit choice is stored in `localStorage` under
`vitepress-theme-appearance`, the key the site and the Marketplace use. The
choice is applied before first paint by setting the `dark` class on
`<html>`. While the setting is System, the theme follows `prefers-color-scheme`
changes live.

## Shell layout

```
┌──────────────┬──────────────────────────────────────┬─────────────────────┐
│ ◧            │ Resources  user scope [⌕ ⌘K] [Update] [Sync 2] ◨        │
│              │                                      │ Details             │
│ ▤ Resources  │ ▾ PENDING SYNC                     2 │                     │
│ ⚠ Needs att. 3│  [*] skill  auth-preflight   reg  U  │ Kind     skill      │
│ ▣ Required 2 │  [ ] mcp    docs-search      reg  U  │ Name     auth-pre…  │
│ ⚠ Diagnostics│ ▾ INSTALLED                       14 │ Registry reg        │
│              │  [*] skill  oncall-triage    reg  U  │ Scope    user       │
│ KIND         │  …                                   │ Status   enabled    │
│  Skills   13 │                                      │ [− Uninstall] [Open]│
│  Commands  1 │                                      │ SESSION             │
│ GROUPS       │                                      │ DIAGNOSTICS  0      │
│  Pending   2 │                                      │                     │
│  Installed14 │                                      │                     │
│ SOURCES   ＋ │                                      │                     │
│  ▢ github…   │                                      │                     │
│  ▢ ~/code/…  │                                      │                     │
│              │ 2 pending sync     ↑↓ move · ⏎ open · s sync              │
│ ◉ Claude · 3 ⚙│                                      │                     │
└──────────────┴──────────────────────────────────────┴─────────────────────┘
  left sidebar           main column                       right inspector
```

The shell is a grid of resizable columns:
`[sidebar] [handle] [main minmax(0,1fr)] [handle] [inspector]`. The sidebar and
inspector open at 260 px and 360 px and resize from their separator handles
(see the visual feedback refinements). The sidebar column is
always docked. A folded inspector's column collapses to `0`, and its contents
are removed from the tab order with `inert`.

### Left sidebar

The sidebar uses the `--gui-s0100` surface and carries no border; the tone step
alone separates it from the main column. It never folds.

- **Top bar** (44 px): empty. On macOS, the bar leaves 72 px of inset on the
  left for the window's traffic lights, and its empty area is a window drag
  region (`--wails-draggable: drag`).
- **Navigation**: icon rows that resemble Codex's "New thread",
  "Automations", and "Skills" rows, in this order:
  - *Resources* (accessible name "All resources") clears the kind, status,
    and source filters and keeps the search. It shows the full list at the top.
  - *Needs attention* and *Required by org* toggle the status filters. Each
    shows its count on the right in mono `--gui-ink-3`; the Needs attention
    count uses the warning tone when above zero. Counts cover the active
    source only, ignoring search and the other facets.
  - *Diagnostics* shows the diagnostics view with its count.
  - Search and pending sync have no sidebar row. The toolbar search pill,
    ⌘K, `/`, the Sync count, and the status bar carry them.
- **Kind**: a label, then a single-column list with one row per kind
  and its count, in the same row style as Groups. A kind with a count of zero
  is hidden unless it is the selected kind.
- **Groups**: a label that is a disclosure control, then one row per
  session group with its row count. Groups start expanded at 720 px window
  height and above, and collapsed below it.
  The pinned Needs attention group is left out, because its filter covers it.
  The list is absent under Kind grouping, where the Kind list covers it.
  Selecting a row scrolls the main list to that group's header and moves
  selection there, using the existing section selection.
- **Sources**: a label with a ＋ icon button ("Sources") that opens the
  Add source modal with focus in its Source location field.
  Below it, one icon row per configured source shows the source label (see
  the sidebar rules below), with an ORG tag where it applies; sources that
  share a layer, kind, and location collapse under one foldable group row.
  Selecting a row browses that source's resources in place (see "Browse by
  source"); a gear button on each row ("Manage source …") opens the same
  Settings tab and reveals that source. The list is read-only; the Settings
  window performs all edits.
- **Footer**: the configured Harness targets as a compact mono summary (for
  example `Claude · Codex +1`), a newer-version notice when there is one (a
  green dot and "v4.3 available"), and a ⚙ icon button ("Settings").

The active Resources or Diagnostics row uses `aria-current="page"` and the
`--gui-layer` overlay with 8 px radius, as in Codex's selected-thread row.

### Main column

- **Toolbar** (44 px, a drag region except over controls):
  - Left: the title "Resources" (pane title), then "user scope" in
    `--gui-ink-3`, as in Codex's "Photobooth polish  photobooth".
  - Right, in order:
    1. A Search pill, styled after the design's `.search-btn`: an icon, the
       word "Search", and `⌘` `K` kbd hints. Activating it expands it in place
       into the search input. The local match status and a "Clear search" ×
       sit inside the pill.
    2. A **View** icon button (stacked rows), which opens the View menu.
    3. An **Update** button, a separate visible secondary button next to Sync,
       with an available-update count badge (`2`, the same neutral mono badge
       as Sync) when updates exist.
    4. A **Sync** button with a sync icon and a pending count badge (`2`) in
       mono. It is the solid primary action only while changes are pending;
       with nothing pending it uses the same secondary style as Update.
    5. A "Set up" button, shown only during first run and hidden while the
       first-run dialog is open.
    6. A divider, then a "Toggle inspector" icon button (◨).
- Refresh is the only action without a visible control. `⌘R` refreshes the
  session; window focus and successful mutations also reload it.
- **Banners** sit under the toolbar for errors, the no-harness notice, and the
  latest-version notice. A banner is a 32 px row on `--gui-s0100` with an icon
  and text. Operation progress is a toast, not a banner (see Notifications).
  The latest-version notice is announced once, in its banner; the sidebar
  footer does not repeat it. The version reads with exactly one leading `v`
  (`releaseVersionLabel` in `release-version.ts`).
- **Resource list**:
  - Group header: a sticky row with a caret, the caps title, and a count on
    the right. Selecting it toggles the group. This resembles Codex's
    "99 unmodified lines" separators.
  - Resource row: 32 px, mono, laid out as in the design's `.resource`:
    - check (an 8 px dot: filled `--gui-signal` when on, a 1.5 px
      `--gui-ink-3` ring when off)
    - kind (`--gui-ink-2`)
    - name (`--gui-ink`, ellipsis; search matches use a `--gui-layer`
      highlight and weight 600)
    - registry (`--gui-ink-3`, ellipsis)
    - `Req` badge when the row is expansion-implied, `Unmet req` warning
      badge when a declared prerequisite is unmet
    - scope tag (right-aligned)
    - harness-override tag, when one applies
  - Hover and selection use the `--gui-layer` overlay; selection also has a
    2 px `--gui-signal` bar on the inline start edge.
- **View menu**: a popover under the View button with two radio fieldsets,
  "Group by" (Status, Source, Kind) and "Then by" (None, plus whichever of
  Kind or Source is not the primary axis). A choice applies at once and is
  kept in the webview's local storage, with no request to the local API.
  Escape closes it and returns focus to the View button; an outside press closes it without moving focus.
  A Then by section nests one level under its parent, indented, and only leaf
  sections list resources. Parent headings contain their child sections so
  sticky status headings stay within the whole group. Needs attention pins to
  the top outside Status grouping.
- **Status bar** (32 px, bottom), styled after the design's `.activity` row
  and Codex's composer footer ("Local ▾ … main"). On the left, the sync status
  in mono, for example a warning dot and `2 pending sync`, which changes to
  `✓ in sync` in `--gui-signal-ink`. On the right, keyboard hints:
  `↑↓ move · ⏎ open · s sync`.
- **Toasts** stack in the bottom-right corner of the main column, above the
  status bar, 16 px from the edge. Each is a card on the View-menu surface
  (`--gui-canvas`, 1 px `--gui-line`, 12 px radius, the shared shadow) with
  an icon and text. The newest notification sits at the bottom. A toast
  never covers the status bar, and its container ignores the pointer.
  - **Progress** shows while an operation runs: a 16 px `--gui-signal` spinner,
    the humanized operation name ending in an ellipsis ("Syncing…", or the
    resource's progressive verb and display name, "Installing <name>…"), and
    the observed phase. With no observed phase, the detail
    line stays empty. A 2 px `--gui-signal` bar sweeps along the
    bottom edge. The toast fades and rises 6 px in on entry.
  - **Notifications** are the existing `aria-live="polite"` list named
    "Notifications". Each has a 3 px accent stripe, and its tone comes from the
    payload's `outcome` field: success uses a `--gui-signal` check, warnings
    use the warning colour, and failures use the danger colour. Notifications
    without an outcome fall back to severity. The first letter is capitalized
    by CSS only.
  - Notifications expire on the controller's timer, and at most three show.
  - Under `prefers-reduced-motion`, the spinner, the bar, and the entry and
    exit fades do not animate.

### Right inspector (foldable)

The inspector uses the `--gui-s0100` surface and has its own 44 px header with
the title "Details". It holds only the selected resource: the caps eyebrow
(kind), the display name in mono, the description in `--gui-ink-2`, and a
`dl` with Registry, Scope, and Status. When the row belongs to a configured
source, Registry shows that source's sidebar label, the same one the filter
chip and browse header title use. When the selected resource declares
prerequisites or has selected dependents, the inspector also shows
**Requires** and **Required by** sections; entries that name another visible
workspace resource render as jump controls that reveal and select that row.
Its actions sit in a row of outlined
buttons, 28 px tall with 8 px radius, each with a leading icon and a text
label. Open resource comes first, `file`. The resource action follows it:
Install and Restore use `plus`, Uninstall and Exclude use `minus`. Uninstall
and Exclude keep neutral text and show the danger text tone only on hover and
keyboard focus. There is no icon-only action. Session drift, Marketplace
discovery, and diagnostics moved to the Diagnostics view (see the fourth
review). The empty state, "Select a resource to inspect it.", is shown
centered in `--gui-ink-3`.

### Folding behavior

- The left sidebar has no fold control. The right inspector folds with ⌘⌥B
  and the "Toggle inspector" button, which stays visible in the main toolbar
  when the inspector is folded.
- The fold state of the inspector is stored in `localStorage`
  (`am-gui-inspector`). A sidebar value left by an earlier build is ignored.
  The automatic fold on an empty workspace is not stored; only a user toggle
  writes the saved choice.
- When the window is narrower than 1000 px, the inspector starts folded and
  opens as an overlay sheet over the main column. Escape and selecting outside
  the overlay close it.
- Folding a panel that contains the focused element moves focus to that
  panel's toggle button.

## Controls

| Control | Style |
|---|---|
| Icon button | 28×28, radius 8, transparent; hover `--gui-layer`; icon 16 px `--gui-ink-2` → `--gui-ink` |
| Secondary button | height 28, padding 10, radius 8, `--gui-s0200` background; hover `--gui-s0400` |
| Primary button | height 28 (toolbar) or 32 (modal footer), `--gui-solid-bg` / `--gui-solid-ink`; the last button in a modal footer |
| Tag | height 20, padding 6, radius 4, `--gui-s0200`, mono caps 11 px `--gui-ink-2` |
| kbd | mono 11 px, padding 2/4, radius 4, `--gui-layer` |
| Toggle switch | `GuiSwitch`: a 36×20 pill `button` with `role="switch"`; on: `--gui-solid-bg` track with a `--gui-solid-ink` knob, as in Codex's "Include unstaged" toggle. Every on/off setting uses it |
| Segmented control | `SegmentedControl`: a `--gui-s0200` track with the selected option raised on `--gui-canvas`. Used for two to four short options. The focus ring shows on keyboard focus only |
| Checkbox | Nuxt UI `UCheckbox` themed so that its checked state uses `--gui-solid-bg` |
| Text input | height 32 (40 in modals), radius 8 (12 in modals), 1 px `--gui-line`, placeholder `--gui-ink-3` |

Nuxt UI components (`UButton`, `UModal`, `UCheckbox`) are
restyled through `app.config` `ui` theme overrides and the adapter tokens. Do
not override per instance.

**Icons**: Nuxt UI's default icon set loads from the Iconify network API,
which a desktop app must not depend on. Add a small `GuiIcon.vue` with inline
16 px SVG paths (1.5 stroke, round joins, as in the design file) for the icons
used: inspector, search, refresh, sync, chevron, plus, folder, gear,
close, check, warning, info, error, file, and external. Set
`aria-hidden="true"` on every icon; the parent control provides the name.

## Modals

All modals follow the Codex "Commit your changes" pattern:

- Width 440 px; 720 px for First run; `min(72rem, 100vw - 2rem)` for Resource
  inspection.
- 20 px radius, `--gui-canvas` background, a large soft shadow, and a 24 px
  inner padding. The scrim has 0.2 alpha in light mode and 0.4 in dark mode,
  with no backdrop blur.
- Header: a single vertically centered row with the optional 36 px icon tile
  (`--gui-s0100`, radius 10), a flexible title (20 px / 600), and a close ×
  icon button. Bare modals keep no shared header.
- Body: label/value rows (label `--gui-ink`, 500; value right-aligned mono
  `--gui-ink-2`), group labels in 500 weight, inputs as specified above.
- **Choice lists**: Codex's "Next steps" list, a rounded group of 44 px rows on
  `--gui-s0100` separated by hairlines, each with a leading icon, a label, and
  a trailing ✓ on the selected row. These replace radio groups where a modal
  asks the user to choose one option.
- Footer: every modal footer is a right-aligned row, with secondary buttons
  first (Cancel, Back, Stay) and the solid primary last. The row wraps to a
  second line rather than overflowing. Buttons are 32 px high.
- Focus is trapped while a modal is open. Escape is the cancel choice, and
  focus returns to the opener. The existing watchers already do this.

Per modal:

| Modal | Icon | Content |
|---|---|---|
| **Settings** (`SettingsWindow`) | gear | A wide window with General, Harness targets, and Sources tabs. See the fourth review. |
| **First run** | sparkle | A three-step flow with a step indicator: a numbered list (`1 Targets`, `2 Telemetry`, `3 Sources`) with no separators, and the current step emphasised (ink) against the others (ink-3). The targets step names each harness by its product name (Claude Code, Factory, Cursor, Windsurf, Gemini CLI, Devin, Codex, OpenCode; unknown ids show the id), tags detected ones with a "Detected" tag, and focuses the first checkbox when it opens. Telemetry consent is a choice list with *no* preselected row ("Share basic telemetry" / "Don't share"), and Continue stays disabled until the user picks one. Cancel writes nothing. |
| **Resource action** (Install/Remove) | none | Label/value rows for the resource, the plan preview as a code card (12 px radius, mono, diff-colored lines), the risk acknowledgement as a toggle switch row, and the primary button "Install" or "Remove". |
| **Confirmations** (quit, sync-and-quit, migration) | exit / sync | The question, then a choice list with the affirmative, negative, and cancel options from `session-interactions`, then "Continue". Escape maps to cancel. |
| **Resource inspection** | file | Two columns: a 240 px file tree on `--gui-s0100` and a preview pane on `--gui-canvas` with a 1 px `--gui-line` border. The preview has a sticky header with the path in mono 12 px `--gui-ink-2`. Markdown files open formatted by default: the body is `--gui-sans` 14 px with verbatim frontmatter in a mono box above it, and a Formatted/Source switch in the header shows the unmodified file. Other files show mono 12 px content. The dialog has a single close control in its header; the footer shows "Retry inspection" only after an error. |

## Keyboard map

The existing bindings stay: ↑/↓ move the selection, Space selects, Enter
activates, and Escape cancels the search.

New bindings, each of which mirrors a visible control except refresh:

| Keys | Action | Control |
|---|---|---|
| ⌘K or `/` | Open the search field | Search pill |
| ⌘⌥B | Toggle the inspector | Toggle inspector |
| ⌘, | Open Settings | ⚙ Settings |
| ⌘R | Refresh | None; keyboard-only |
| `v` | Open the View menu | View |
| `s` (focus on the list) | Sync | Sync |

Single-letter keys are ignored while focus is in a text input or a modal is
open.

## Accessibility and test compatibility

- Keep every existing accessible name, role, and `id` on the controls that the
  Vitest and Playwright suites select (`Search`, `Search resources`,
  `Clear search`, `Sync`, `Update`, `Set up`, `Sources`,
  `Settings`, `Quit`, `Open resource`, the group toggles, the `listbox` and
  `option` rows, and the regions "Resources", "Detail", "Notifications",
  "Marketplace discovery health", and "Diagnostics").
- Refresh is the exception to visible controls. `⌘R` remains keyboard
  reachable without a toolbar button.
- **Quit** stays a visible control: an icon button at the bottom of the
  sidebar footer, also bound to ⌘Q through the native menu.
- The suites reference these classes: `workspace__row--selected`,
  `workspace__group-toggle--selected`, `workspace__name-match`, and the
  inspection, release, and settings classes listed by
  `rg '\.(workspace|resource-inspection|settings)__' src/*.test.ts tests/`.
  Keep these class names on the restyled elements so that tests continue to
  assert behavior rather than markup.
- New controls (panel toggles, the theme control, sidebar navigation and
  group rows) need accessible names, keyboard operation, and Vitest coverage
  of both.
- Contrast: `--gui-ink-3` on `--gui-s0100` must clear 4.5:1 at 12 px mono.
  Check both themes and raise to `--gui-ink-2` wherever a value falls short.

## Spec impact

The restyle changes no session behavior. Folding the inspector, the theme choice,
and the new shortcuts are additional presentation controls under the existing
`gui-shell` keyboard and accessible-name requirement. Commits that only
restyle carry `Spec-Impact: none — presentation-only GUI restyle`.

## Refinements from the first review

A review of the first shell build (1280×832, light theme, 83 enabled rows,
9 sources, 7 diagnostics) found the problems below. Each entry names the
observed defect and the rule that replaces the earlier text. Where a rule
here conflicts with an earlier section, this section wins.

### Window chrome

- *Observed*: the window keeps the native macOS title bar, so the title
  "Agent Marketplace" takes a 28 px band above the app, and the sidebar's
  72 px traffic-light inset pushes the "Toggle sidebar" button into empty
  space.
- *Rule*: on macOS the window uses a hidden-inset title bar with full-size
  content (Wails `mac.TitleBarHiddenInset()`). The traffic lights sit inside
  the sidebar's 44 px top bar, after the 72 px inset. The window title stays
  set for the Dock, the window menu, and accessibility. Linux keeps its native
  decorations. The window's minimum size is 760×520 px, so the docked sidebar
  and the main column always fit.

### Resource rows: a name-first ledger

- *Observed*: each row prints `registry/kind/name` as one string, so the
  registry prefix varies from row to row, the alphabetical order of names is
  invisible, and the eye cannot find a name without reading the whole line.
  The kind column from the layout above was never built. The check glyph is
  `[x]`, not `[*]`.
- *Rule*: a row is a grid of fixed columns:
  `check 3ch · kind 9ch · name 1fr · registry minmax(0, 16ch) · scope 6ch · override auto`.
  - **check**: an 8 px dot, filled `--gui-signal` when on, filled
    `--am-color-status-warning` when excluded, and a 1.5 px `--gui-ink-3`
    ring when off, in both themes. A column of black `[x]` read as noise,
    and bracket glyphs still read as code; a column of green dots reads as
    "these are on".
  - **kind**: the kind ID in `--gui-ink-2` (`skill`, `command`, `subagent`,
    `hook`, `mcpserver`). Kind, registry, and scope use `--gui-ink-2`, not
    `--gui-ink-3`: at 11–12 px, ink-3 measures about 3.3:1 on white, below
    the 4.5:1 rule.
  - **name**: the display name in `--gui-ink`, weight 500, with search
    highlighting. It is the only element that carries weight.
  - **registry**: ellipsis, right-aligned before the scope.
  - **scope**: a quiet lowercase label for `user`, the default
    scope. `organization`, `project`, and `local` render as a tag
    (`--gui-s0200`), because they are the exceptions worth seeing. The
    element keeps its full scope text.
- Selection uses `--gui-s0200`, one step above hover (`--gui-layer`); before
  this change both used the same tone, and the selected row disappeared
  under the pointer. The 2 px signal bar stays.
- The sticky group header gets a hairline (`--gui-s0200`) on its bottom edge
  so that rows scrolling under it don't run into the caps title.

### Sidebar

- *Observed*: source rows print absolute paths that are cut at the end
  (`/Users/alexandergr/code/ai…`), so every row starts with the same prefix
  and the part that identifies the source is hidden. The folder icons
  shrink by different amounts as the label grows, so they don't line up.
- *Rule*: a source row shows a short label. A named directory or Git source
  shows its configured name. An unnamed directory shows its last two path
  segments (`resources/skills`), and an unnamed Git source shows its host and
  repository name (`github.com/org/repo` → `org/repo`). A Marketplace source
  always shows its endpoint host, with its port and last path segment, whatever
  its name. The full location stays in the tooltip and the accessible
  name. The leading icon matches the source kind: folder for directories,
  branch for Git, globe for Marketplace. No icon may shrink: `GuiIcon` is
  `flex: none` everywhere.
- Group rows show a 6 px dot before the label in the group's tone:
  `--am-color-status-warning` for Malformed and Stale, danger for Broken, and
  `--gui-signal` for Pending when its count is above zero. Other groups have
  no dot. A dot appears only when the count is above zero.
- The footer collapses into one 32 px row: a signal dot and the harness
  summary in mono on the left, and the Settings and Quit icon buttons on the
  right. The summary has the visible prefix `targets` in `--gui-ink-3`, so
  `devin · factory` no longer floats unlabeled. The newer-version notice, when
  present, sits above that row.

### Toolbar and status bar

- *Observed*: Update is an outlined button beside the solid Sync button, so
  the toolbar has two heavy shapes competing for attention.
- *Rule*: Update uses the secondary button style from the Controls table
  (`--gui-s0200` fill, no border). Sync stays the only solid control in the
  window. Nuxt UI's soft neutral variant fills with `--ui-bg-elevated`, which
  is the canvas, so secondary buttons add the shared
  `.gui-button--secondary` class rather than remapping that token, which
  menus and popovers also read.
- The status bar's `✓` takes `--gui-signal` in both themes; the words
  `in sync` keep `--gui-signal-ink`. A pending count shows `~` in
  `--am-color-status-warning`.
- The keyboard hints (`↑↓ move · ⏎ open · s sync`) stay hidden until the
  first arrow, Enter, or Tab key press in the session, then stay visible.

### Inspector

- *Observed*: the resource title repeats the row's `registry/kind/name`
  string; the Session section is two loose sentences; and the Diagnostics
  section prints full raw messages, so seven warnings fill the whole
  inspector and push the rest out of view.
- *Rule — resource header*: a caps eyebrow `kind · registry`, then the
  display name as the title (mono 14 px / 500), then the description. The
  `dl` keeps Registry, Scope, and Status; Status leads with a 6 px
  dot (signal when enabled or installed, warning otherwise).
- *Rule — session*: each line is a key/value row with the key in
  plain words: "In sync" for `ready`, "Changes pending" for `pending`, and
  "Sync failed" for `failed`, each with a status dot (signal, warning, danger).
  The raw drift value is not shown.
- *Rule — discovery*: each endpoint is one line: the label, then a colon and
  plain-language health with its resource count, for example
  "mp: results are current (1 resource)". Current results say "results are
  current", cached results say "showing saved results from an earlier check",
  and a cache miss says "not checked yet". Partial results add "; only part of
  the catalog is shown, search to find more". No middle dots.
- *Rule — messages*: an absolute path in a diagnostic message breaks at its
  slashes instead of mid-word. The full message stays copyable with Copy
  diagnostics.
- Diagnostics appear in the Diagnostics view, not in the inspector.
- The empty state shows the `file` icon above "Select a resource to inspect
  it."
- When the selection changes, the resource section fades in and rises 2 px
  over 150 ms. Nothing else animates on selection.

## Refinements from the second review

A second review of the shell (1568×1018, light theme, 83 enabled rows,
8 sources, 28 diagnostics) found the problems below. Where a rule here
conflicts with an earlier section, including the first review, this section
wins.

### Resource rows: exceptions travel with the name

- *Observed*: the kind column clips `mcpserver` to `mcpserve…`. The scope
  column prints `user` on all 83 rows, which adds a column of noise and no
  information. The registry column is 16ch, so `agent-marketplace` and longer
  registry names are cut on most rows. The override badge and the scope tag
  are `auto` columns, so a row that carries either one shifts its registry
  out of line with its neighbors.
- *Rule*: the row grid is
  `check 3ch · kind 10ch · name 1fr · registry minmax(0, 24ch)`. Registry is
  the last column on every row, so it lines up down the whole list.
  - **kind**: 10ch fits every kind ID (`mcpserver` is the longest) without
    an ellipsis.
  - **name cell**: the name, then any exceptions as inline tags after an 8 px
    gap: the scope tag for `organization`, `project`, or `local` (read `Org`,
    `Project`, or `Local`), and the harness override badge, which reads
    `Only <harness names>` (for example `Only Claude Code, Devin`) in an
    outlined style. The name keeps priority; a long status reason
    shrinks and truncates before it can cover the registry column.
  - **scope**: the default `user` scope shows nothing visible. The
    `workspace__scope` element is kept with its full text but is visually
    hidden (`.gui-visually-hidden`), so the row's text and accessible content
    still include the scope.

### Inspector

- *Observed*: "Remove Resource" is a solid black button. It is the heaviest
  shape in the inspector and the second solid control in the window, and it
  is destructive. The eyebrow uppercases the registry, so `.devin` reads as
  `.DEVIN`, and it repeats the Registry row just below it. The Session
  section repeats the Harness targets that the sidebar footer already shows,
  and Marketplace discovery sits inside Session although it is not session
  state.
- *Rule — resource actions*: the resource action and "Open resource" both
  use the secondary button style (`.gui-button--secondary`), side by side.
  Sync stays the only solid control in the window. Remove and Exclude color
  their label and icon with `--am-color-status-danger`; Install and Restore
  keep `--gui-ink`. The visible label is the verb alone ("Install",
  "Remove", "Exclude", "Restore"). The accessible names stay
  "Install resource", "Remove resource", "Exclude resource", and
  "Restore resource", which start with the visible label.
- *Rule — eyebrow*: the eyebrow shows only the kind, in caps. The Registry
  row names the source, in its own case.
- *Rule — session*: Session holds the drift row only ("In sync" with its
  status dot). The inspector is hidden while Diagnostics is shown. The Harness targets live in the sidebar footer.
- *Rule — discovery*: Marketplace discovery is its own inspector section,
  with its own label and hairline, between Session and Diagnostics.

### Diagnostics: one row per problem

- *Observed*: 28 diagnostics render as 28 rows. Most share the code
  `subagent.devin.model-default` and differ only in the subagent named near
  the end, so the visible text repeats eight times and the list fills the
  inspector. Rows are keyed by code, so rows that share a code collide:
  Vue reuses one element for all of them, and expanding one expands all.
  Every row starts with `warning:`, which repeats what the icon says.
- *Rule*: diagnostics are grouped by severity and code. Each group shows its
  severity icon, first message, and a `×N` tag when multiple diagnostics share
  it. Only multi-message groups have a separately named expand button with
  `aria-expanded`; expanding lists every message in mono 11.5 px
  `--gui-ink-2`. Message text stays outside buttons and can be selected.
  "Copy diagnostics" copies each input diagnostic in order as
  `<severity> <code>: <message>` lines. Groups are ordered errors, then
  warnings, then info, and by first appearance within a severity. The
  section's caps count stays the total number of diagnostics.
- The `warning:` prefix is no longer visible. The severity word stays in the
  row as visually hidden text, so assistive technology still announces it.

### Sidebar sources

- *Observed*: Marketplace sources show the full host
  (`agent-marketplace.is.adyen…`), which truncates. Two Marketplace sources
  on the same domain therefore render as the same cut-off string.
- *Rule*: a Marketplace source shows its configured source name unless that
  name is missing or the generic `marketplace` / `marketplace-<n>`; those
  sources show the full endpoint hostname, then `:port` when present, and the
  last path segment when the URL has a path. The full location stays in a
  themed tooltip and the accessible name, and the ORG tag still marks
  organization sources.
- *Rule — source browse header*: the title is the sidebar label. The location
  line shows the last two path segments (`shortSourceLocation`), with the full
  location in its `title`. Source actions still copy the full location.

## Implementation plan

1. **Tokens and theme**: add `design-tokens.css`, the before-paint theme
   script in `index.html`, a `useAppearance` composable, and Nuxt UI theme
   overrides. Remove the import of the web adapter.
2. **Shell**: add `AppShell.vue`, a three-column grid with `Sidebar.vue`,
   `Inspector.vue`, fold state, shortcuts, and narrow-window overlays. Add
   `GuiIcon.vue`.
3. **Workspace**: split `WorkspaceView.vue` into `MainToolbar.vue`,
   `ResourceList.vue` (groups and rows), and `StatusBar.vue`. Keep the
   selection, search, and anchoring logic in the existing view and controller.
   Only the template moves.
4. **Modals**: add a shared `GuiModal.vue` (icon tile, title, close, body,
   footer slots) and `ChoiceList.vue`, then move all six modals onto them.
5. **Verification**:
   - `pnpm run check` (API drift, build, typecheck, Vitest) and
     `pnpm run test:e2e`.
   - Screenshots in light and dark at 1440×900 and 900×700, with each panel
     open and folded, and with each modal open.
   - A keyboard-only pass over every control.

## Refinements from the third review

A third review (1280×832 and 900×700, light and dark, a 40-character search
query, an empty workspace) found the problems below. Where a rule here
conflicts with an earlier section, this section wins.

### Source form and source list

- *Observed*: the Location, Ref, and Subpath inputs have no border and a
  transparent background, so the fields are invisible. The source kind is a
  column of radio rows above the form.
- *Rule*: inputs use the shared `.gui-input` class: 40 px high with a 12 px
  radius in modals, a 1 px `--gui-line` border, a `--gui-canvas` background,
  and `--gui-ink-3` placeholders. Each field is a label above a full-width
  input, and locations, refs, and paths are typed in mono. The source kind is
  a full-width segmented control, followed by one line in `--gui-ink-2` that
  says what that kind is.
- *Rule — source fields*: the location field is named for the kind: "Folder"
  (`~/code/my-registry`), "Repository URL"
  (`https://github.com/org/repo.git`), or "Marketplace URL"
  (`https://marketplace.example.com`). A Git source adds "Branch, tag or
  commit" (placeholder `default branch`; optional) and "Folder in repository"
  (`optional`) side by side. The
  accessible names stay "Source location", "Source ref", and "Source subpath".
  The legend and labels share `.source-form__label`: sans, 13 px, medium
  weight, and sentence case. Enter in a text field submits a valid form.
- *Rule — source errors*: field errors sit directly below their input in
  12 px `--am-color-status-danger`, with a matching danger border,
  `aria-invalid`, and an instance-unique `aria-describedby` target. A field
  error clears on edit; hints for invalid values appear after blur or a submit
  attempt. A blank field never shows a hint: the submit button is disabled
  instead. Request errors without a field and add-owned mutation diagnostics
  sit once below the form inside the Add source modal.
- *Rule — source action and validation*: Add source is aligned to the form's
  right edge at content width, without a fixed width. In the Add source modal
  it is the solid primary button, 32 px high, after a secondary Cancel; in
  First run it keeps the secondary style. It stays disabled until
  a directory location is non-blank, a Git location is accepted by the existing
  GUI add-source API/config admission rules, or a
  Marketplace location is an absolute HTTP(S) URL.
  Directory existence remains a server check.
- *Rule — native directory picker*: place Browse… beside the Location input,
  outside its label. Keep the Location error below the input row. Show Browse
  only for native directory forms, and do not submit when it is activated.
- *Observed*: each source is a row of text with a labelled Remove button. The
  footer button reads "Cancel", but the dialog applies each change at once.
- *Rule*: each source is a card (`--gui-s0100`, 12 px radius, 12 px padding)
  with the kind icon, the location in mono (wrapping), and a `DIRECTORY`,
  `GIT`, or `MARKETPLACE` tag. A meta line in mono `--gui-ink-2` joins the
  ref, the subpath, and `layout <harness>`, each when set, with ` · `, as in
  `main · skills · layout devin`. Remove is a 28×28 trash icon button in
  `--am-color-status-danger`. Organization sources carry an `ORG` tag and no
  Remove. The modal has one solid button, "Done". "Add source" is the
  secondary style.

### Add source modal

- *Observed*: adding a source meant an inline form at the top of Settings →
  Sources, so the sidebar "+" opened Settings and the add outcome was not
  visible where the user started it.
- *Rule*: "Add source" is a modal titled "Add source" with the shared source
  form (Directory registry, Git registry, Marketplace endpoint) and a footer
  row of Cancel and the solid Add source. It opens from
  the sidebar "+", the empty-state "Add a source", and the Add source button in
  Settings → Sources. Settings → Sources has no inline form.
- *Rule — preview*: for a directory or Git source the form's primary button
  reads "Preview source" ("Loading preview…" while it loads). The preview
  replaces the form and widens the modal to 720 px: a count line ("3 resources at `0123456789ab` on `main`",
  or "3 resources in this folder"), the kinds counted in `--gui-ink-3`
  ("2 skills, 1 command"), the location in mono, and a bordered list that
  scrolls past 380 px with one row per resource: kind, mono name over a
  description of up to two lines, and a switch at the right edge. Switches
  start off; "Install all" above the list sets every one. The confirm button
  reads "Add source", or "Add source and install N" once N are on.
  A resource that cannot be read is listed in the danger colour with its
  problem, has no switch, and is left out of the count. An empty source says where resources
  are expected. The footer is Back, which returns to the form with its values
  kept, and the solid Add source, which takes focus. A Git source is added at
  the previewed ref. A Marketplace endpoint has no preview; its button reads
  "Add source".
- *Rule — failure copy*: a source that cannot be loaded or added shows one
  plain sentence ("Couldn't reach the repository. Check the URL and your
  network connection.") with the original error text under a "Details"
  disclosure, in mono.
- *Rule — pending*: while the add is pending the primary button reads "Adding…"
  and is disabled, and the modal is not dismissible.
- *Rule — settle*: the modal closes when the add settles without an add-source
  mutation failure. On failure it stays open, shows the diagnostics once
  below the form, and keeps the submitted draft. Focus returns to the opener
  when it is enabled, else to the selected Settings tab.
- *Rule — stacking*: opened from Settings, Settings stays open beneath the
  modal and keeps its tabs.
- *Rule — no repeats*: Settings does not show the modal's add failure at its
  top. Mutation errors from other operations keep their place at the top.

### Settings

- *Observed*: Settings and Sources were separate modals, and Settings
  repeated the source lists.
- *Rule*: one window, titled "Settings", with three tabs. The entry points
  decide the first tab: the gear opens General, and source rows (revealing
  that source) open Sources. The sidebar "+" and the empty-state "Add a
  source" open the Add source modal instead. The
  window is 960 px wide and a fixed 520 px tall (or the viewport minus 48 px,
  whichever is smaller), so switching tabs does not resize it. The pane scrolls
  inside the window, so long tabs such as Sources scroll rather than growing
  the dialog. Its sections are described in the fourth review.

### Toolbar search

- *Observed*: while editing, the search pill stays as an empty icon box
  beside a separate input. After Enter the pill reverts to "Search ⌘K", and
  the query sits in a status line that overflows into the Update button. The
  title "Resources" clips at 900 px.
- *Rule*: the pill and the input share one slot. While editing, the input
  replaces the pill, with the search icon inside its box at about 14 rem.
  When a query is applied, the pill shows the query, ellipsized at about
  10 rem, and the local count, as in `review · 2`. The `role="status"`
  element keeps its text and is visually hidden. The title never shrinks,
  and the toolbar does not overlap at 900 px or 1280 px with a 40-character
  query.

### Modals

- *Observed*: in Sources and Settings, the primary button scrolls below the
  fold at 832 px height.
- *Rule*: the modal header and footer stay fixed, and only the body scrolls.

### Resource action dialog

- *Observed*: Decline and Cancel do the same thing. When the plan fails,
  the disabled "Confirm install" sits first, above "Retry plan".
- *Rule*: Decline is removed. With a plan error and no plan, Confirm is not
  rendered, so "Retry plan" is the first, solid button. When a plan exists,
  Confirm stays first.

### Resource rows

- *Observed*: grouping by source repeats the registry on every row, and
  grouping by kind repeats the kind.
- *Rule*: when Group by or Then by is `source`, the registry column is
  hidden and the name column takes its space. The kind column is hidden
  when either axis is `kind`. Hidden columns keep their text for assistive
  technology.
- *Observed*: a broken, malformed, or stale row shows its group but not the
  reason in its status.
- *Rule*: such a row shows the reason as an inline tag after the name. The
  reason is the part of the status after the first `": "`, or the whole
  status when there is none. Broken uses danger text. Malformed and stale use
  warning text. The reason tag shrinks and truncates, preserving room for the
  resource name and source column.

### Empty states and sidebar

- *Observed*: a workspace with no resources shows an empty list, and so does
  a search with no matches.
- *Rule*: a final snapshot with no resources shows a centered empty state,
  "No resources yet", with a secondary "Add a source" button that opens
  Sources. A search with no matches shows "No resources match “{query}”." in
  `--gui-ink-3`. The sidebar omits the Groups section when there are no
  groups, and the Kind section when no kind has rows. With no resources the
  inspector folds unless the user has saved an open choice, and Update and Sync
  are disabled when no source is configured.
- *Observed*: a sidebar source shows its location, such as
  `platform/agent-skills`, while the rows and group headers from that source
  show the registry name, so the two do not match.
- *Rule*: a configured source that has a matching row identity is labelled
  with the rows' source label. Other sources keep the location label. The
  full location stays in the tooltip and the accessible name.

## Refinements from the fourth review

A fourth review covered the tabbed Settings window, the Diagnostics view, the
resource header, quit, and target loading. Where a rule here conflicts with an
earlier section, this section wins.

### Settings window

- A left rail (220 px, `--gui-s0100`, right hairline) holds a caps "Settings"
  label and six tabs with icons, in this order: General (gear), Harness
  targets (target), Install mode (branch), Backups (file), Logging (view), and
  Sources (folder). The tablist is vertical. Arrow keys, Home, and End
  move between tabs. Each tab has `aria-controls`, and the tabs roving-focus.
- Below 720 px the rail collapses to icons. The labels stay as visually hidden
  text, so the tabs keep their accessible names.
- The pane shows the tab title as its heading and scrolls. Content is rows,
  each at least 52 px: on the left a label (13 px / 500) with an optional
  one-line hint in `--gui-ink-3`, and the control at the right edge. Rows are
  separated by `--gui-s0200` hairlines and carry no section headings. Inputs
  in rows are 32 px high with an 8 px radius.
- A setting with described options is a stacked row: the label, then a
  full-width choice list whose rows each carry a one-line description and a
  trailing ✓ on the selected one.
- General has the Theme row with the preview tiles, the switch "Show when a
  new release is available", and the Telemetry choice list ("Don't share",
  "Share basic telemetry", "Share detailed telemetry"), each saying what is
  sent.
- Install mode has the "Install resources as" choice list with Symlinks
  (default) and Copies, then "For one agent": one row per user target, named
  by product name, with a segmented control (Default, Symlinks, Copies).
- Backups has the switch "Keep backups before changing agent files" (hint:
  where they are saved) and number fields "Keep backups for" (days) and
  "Backups per day".
- Logging has the switch "Write a log file", a Log level segmented control
  (Debug, Info, Warning, Error), "Log file path" (mono, 360 px, with the
  default path as its placeholder), "Rotate log at" (MB), "Keep old logs"
  (logs), "Delete logs after" (days), and the switch "Compress old logs".
- Number fields are 64 px, right-aligned, without spin buttons, followed by a
  fixed 32 px unit slot so the fields line up.
- Fields that only matter while a switch is on (the Backups counts, every
  Logging field below "Write a log file") are disabled and dimmed while the
  draft has that switch off.
- The footer pins to the bottom of the pane on every tab, with Save changes
  solid and Discard as a quiet secondary. A "Default: X" hint and the Reset
  link share one line under the label; the hint appears only when the field's
  value differs from its default.
- Each global settings tab ends with a bar: "Unsaved changes", Discard, and the
  solid Save changes, which stays disabled until a field changes and passes
  its minimum (inline message below the field). A user-set field shows a Reset
  link that clears it to its default. A field the organization locks is
  disabled with "Set by your organization". A field at its built-in default
  shows "Default: X"; one that only an organization sets shows "Organization
  default: X". Saves go through `save-settings` and show "Settings saved".
- Harness targets lists the user targets as rows with checkboxes, organization
  targets as a read-only list with a lock, and a sticky bottom bar. The bar
  shows "Unsaved changes" while the draft differs, then Revert (disabled when
  clean) and the solid Save targets.
- The draft survives tab switches. Saving keeps the window open: the submitted
  selection stays on screen until the write settles, and the controller then
  reloads the saved configuration. Closing the window discards an unsaved draft.
- Sources holds a "Search sources" field shown only above six configured
  sources, the user source cards (grouped and foldable when sources share a
  location; see Sources navigation), the inline removal confirmation,
  organization sources, the add form, and the managed-outside footnote at the
  bottom. A named user source leads with its name, with its location beneath
  it. Kind tags read "Directory", "Git", "Marketplace", and "Organization". The
  trash button appears on card hover or keyboard focus only.

### Diagnostics view

- A "Diagnostics" row in the sidebar sits after Pending sync. Its count is
  tinted danger when any diagnostic is an error, warning when any is a
  warning. The active Resources or Diagnostics row carries
  `aria-current="page"` and the active background style.
- Selecting it replaces the main column with the Diagnostics view: a Session
  card (drift), the Marketplace discovery region when discovery is enabled, and
  the grouped diagnostics list. Messages wrap and remain selectable. A
  separately named expand button appears only for groups with multiple
  messages and works with Enter and Space. "Copy diagnostics" copies all
  messages in input order as `<severity> <code>: <message>` lines, preferring
  `window.runtime.ClipboardSetText` when available and otherwise using
  `navigator.clipboard.writeText`. The button shows "Copied" only after a
  successful write. An empty list reads "No problems found."
- Resources, a group, a search, or the empty-state action returns to the
  resource list. The toolbar title follows the view. List shortcuts are inert
  while Diagnostics is shown.

### Resource header

- Remove and Exclude are a trash icon at the top right of the resource
  header. The accessible name stays "Remove resource" or "Exclude resource",
  and the tooltip is the verb. Install and Restore keep their text buttons in
  the action row.

### Quit

- The sidebar Quit button and a native close request exit at once when no
  changes are pending and no operation is running or requested. Otherwise they
  open the confirmation. A quit before the final snapshot also opens it, with
  the copy "Still checking for unsynced changes."

### Startup

- Until inventory resolves, the sidebar shows "Loading targets…" in place of
  "No harnesses", and the no-targets notice stays hidden. The notice appears
  only after inventory or final with no targets.

## Visual feedback refinements

- The toolbar places the secondary Update action before the solid Sync action.
  Update keeps its accessible name and shows a mono `--gui-signal` count only
  when the latest update preview reports added or changed user resources.
- The sidebar and inspector have keyboard-focusable vertical resize handles.
  The sidebar opens at 260 px (200–400); the inspector opens at 360 px
  (280–560). Arrow keys move 16 px and Home/End choose the limits. Integer
  widths persist under `am-gui-sidebar-width` and `am-gui-inspector-width`;
  missing or malformed values use the defaults.
- Resource action dialogs omit the header tile, lead with plain-language
  action and availability copy, and keep the plan in a collapsed
  "Technical details" disclosure. Risk-free Install and Restore submit without
  opening the dialog; plans that need acknowledgement, preparation errors,
  Remove, and Exclude keep confirmation. A 16 px signal spinner accompanies
  visible plan preparation and submission; the risk acknowledgement stays
  visible.
- Progress titles name the operation, end with an ellipsis, and resource
  actions retain the resource name through settlement. Detail shows only an
  observed phase; typed notification outcomes determine toast tone.
- Settings' Add source button uses `.gui-button--secondary` with a leading
  plus icon.
- The native icon uses a rounded ink tile and the slanted green-and-white A
  mark from `site/public/brand/favicon.svg`, rasterized from
  `packaging/gui/icon.svg` without changing package metadata.

## Refinements: sources navigation

Where a rule here conflicts with an earlier section, this section wins.

### Source grouping

- *Observed*: several sources can share one repository or registry and
  differ only in subpath, so one top-level row per source repeats the same
  location and pushes the other sources out of view.
- *Rule*: sources in the same layer (user or organization) with the same
  kind and location collapse under one foldable parent row, in the sidebar
  and in Settings → Sources. A source with no sibling is not wrapped. The
  parent is a `button` with `aria-expanded` and an accessible name naming
  the group; it shows the shared label (the sidebar source label, or the
  location in Settings) and the child count. Children indent and show their
  subpath, or `/` when empty, plus the ref when set. Groups start expanded;
  fold state is session-only and kept separately for the sidebar and for
  Settings → Sources.

### Sidebar source deep links

- *Observed*: a sidebar source row opened only the Sources tab, so the user
  still had to find the source in the list, and the ＋ left focus on the
  tab rather than in the form.
- *Rule*: the "Manage source" gear on a sidebar source row opens
  Settings → Sources, clears
  any active source search, unfolds the group that holds the source,
  scrolls its card into view, focuses it, and marks it highlighted
  (`data-highlighted` and `aria-current`). The highlight clears when
  Settings closes or another reveal happens. The ＋ "Sources" button opens
  the Add source modal with focus in its "Source location" field; its
  accessible name stays "Sources".

### Source search

- *Observed*: with many configured sources, the Sources tab has no way to
  narrow the list.
- *Rule*: Settings → Sources has a "Search sources" field above the lists.
  It filters the user and organization lists by source name, label,
  location, and path, case-insensitively. A group stays when any child
  matches and shows only matching children. No match shows
  "No sources match “{query}”." Clearing the field restores the full list,
  and the query resets each time Settings opens.

### Browse by source

- *Observed*: activating a sidebar source opened Settings and left Resources
  mixed across sources.
- *Rule*: activating a source selects it in Resources. A named, clearable
  filter stays visible while its descriptor is unavailable, and clearing it
  changes only the source filter. Search, grouping, counts, and configuration
  stay unchanged. Source labels are display text, not identity. A Marketplace
  row matches only its opaque verified endpoint association; a missing
  descriptor or association shows no rows. Manage source remains a separate
  action that opens and focuses the matching Settings entry.
- Eligible Marketplace browse loads cached rows first and fetches later pages
  in the background, independent of search. Search changes the visible rows
  but not browse. Diagnostics keeps browse health while a query is active.
  Clearing search restores the latest browse rows. A later-page failure keeps
  received rows and marks the catalog incomplete.

### Workspace facets and source context

- *Rule*: the sidebar offers one kind facet and one status facet at a time.
  Needs attention means stale, broken, or malformed rows; Required by org
  means rows marked required. The facets intersect with the source and search
  filters. Their chips clear independently, and a quiet "Clear filters" text
  button at the right end of the filter bar clears them all at once, moving
  focus to "All resources". The separate "All resources"
  action clears source and facets without clearing search; the existing
  Resources and group navigation keep their current filter behavior.
- *Rule*: facets use the existing sidebar row and token styling. The facet
  and group region is bounded and scrollable; Sources keeps its own
  nonzero-height scroll list, and the footer remains fixed when the window is
  short. Kind choices form a compact grid rather than extending the sidebar
  into a long fixed list.
- *Rule*: while a source is selected in Resources, a compact header shows its
  projected kind, location, and any ref or subpath. Its problem count includes
  only attributable stale, broken, or malformed rows. "View source problems"
  applies Needs attention without clearing other filters. The header actions
  copy only the projected location, offer browser opening only for safe
  absolute HTTP(S) locations, and offer removal only for editable user
  sources.
- *Rule*: source removal from the header opens Settings → Sources and the
  existing confirmation for the same source. Settings remains the only place
  that confirms and performs the removal.
