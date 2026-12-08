# Design: Desktop GUI resource prerequisites

## Overview

The desktop GUI renders session state projected through `internal/session` and `internal/localapi` onto `api/gui-local.yaml` (`gui/src/generated/api.d.ts`). To keep prerequisite classification identical across TUI and GUI, prerequisite row annotation is shared in `internal/session` and projected onto `SnapshotRow`.

## Session and local API projection

1. **Shared prerequisite annotation (`internal/session`):**
   - For each resolved (non-available, non-malformed) row, derive:
     - `Implied`: `artifact.Implied && !artifact.PreviewOnly` (true only for expansion-selected implied resources).
     - `Requires`: valid declared prerequisites from `catalog.RequirementsFromResource(artifact.Resource)` in declaration order, each classified into exactly one state matching the TUI contract:
       - `met`: satisfied by a directly selected resource of the same kind and name.
       - `implied`: satisfied by an expansion-selected implied resource.
       - `preview`: expansion is disabled and the prerequisite is in the implied preview (and not explicitly excluded).
       - `excluded`: unmet with reason `excluded`.
       - `unmet`: any other unmet reason.
     - `HasUnmetPrerequisites`: true when any entry in `Requires` has state `unmet` or `excluded`.
     - `RequiredBy`: selected dependents from `artifact.RequiredBy` prerequisite provenance only, never derived from collection provenance.
   - Redact URL credentials in provider hints (`registry` and `path`) and sanitize all registry-authored strings of control characters before serialization in `internal/localapi`.
   - Resolve an optional target `rowId` for each `requires` and `requiredBy` entry against the current snapshot's visible rows by `(kind, name)` (preferring a selected/resolved row over an available row when multiple rows match). Omit `rowId` when no matching row exists in the snapshot.

2. **OpenAPI contract (`api/gui-local.yaml` -> `gui/src/generated/api.d.ts`):**
   - Add `PrerequisiteState` enum: `met | implied | preview | excluded | unmet`.
   - Add `PrerequisiteEntry` (`kind`, `name`, `state`, optional `hint`, optional `rowId`) and `PrerequisiteRef` (`kind`, `name`, optional `rowId`).
   - Add required fields to `SnapshotRow`: `implied` (boolean), `hasUnmetPrerequisites` (boolean), `requires` (array of `PrerequisiteEntry`), `requiredBy` (array of `PrerequisiteRef`).
   - Regenerate `gui/src/generated/api.d.ts` with `node scripts/generate-api.mjs` so the contract drift test passes.

## Desktop GUI presentation and navigation

1. **Resource list (`gui/src/ResourceList.vue`):**
   - Follow `gui/DESIGN.md` ("exceptions travel with the name"):
     - When `row.implied` is true, render an inline `Req` badge in the name cell.
     - When `row.hasUnmetPrerequisites` is true, render an inline `Unmet req` warning badge in the name cell.
     - Preview-only rows (`implied: false`) and rows with no prerequisite relationship render unchanged.

2. **Details inspector (`gui/src/Inspector.vue` and `gui/src/WorkspaceView.vue`):**
   - Render a **Requires** section below the action buttons only when `selected.requires.length > 0`, preserving declaration order. Each item displays its kind, monospace name, exactly one status badge (`met`, `implied`, `preview`, `excluded`, or `unmet`), and optional redacted provider hint as plain text (never HTML or external links).
   - Render a **Required by** section only when `selected.requiredBy.length > 0`, listing each dependent's kind and monospace name.
   - When an item carries `rowId`, render its target label as a keyboard-accessible `<button>` that emits `selectRow(rowId)`. `WorkspaceView.vue` handles `selectRow` by revealing the row if hidden by the current search query, source filter, or folded section, selecting it, and scrolling it into view.
   - When `rowId` is absent, render the item as non-interactive plain text.
   - Malformed prerequisite declarations keep their existing Diagnostics warning without rendering empty prerequisite sections.
