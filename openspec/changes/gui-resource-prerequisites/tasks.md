# Tasks: Show resource prerequisites in the desktop GUI

## 1. Shared session prerequisite annotation

- [ ] 1.1 Share prerequisite row annotation (`Implied`, `HasUnmetPrerequisites`, `Requires`, `RequiredBy`) in `internal/session` so TUI and GUI consume one canonical classification.
- [ ] 1.2 Ensure collection provenance never leaks into `RequiredBy`, preview-only rows never set `Implied`, and malformed declarations preserve existing diagnostics.

## 2. Local API contract and serialization

- [ ] 2.1 Extend `SnapshotRow` in `api/gui-local.yaml` with `implied`, `hasUnmetPrerequisites`, `requires`, and `requiredBy` (including optional `rowId` resolved against visible snapshot rows).
- [ ] 2.2 Serialize sanitized, credential-redacted prerequisite fields in `internal/localapi/` and regenerate `gui/src/generated/api.d.ts` via `cd gui && node scripts/generate-api.mjs`.
- [ ] 2.3 Add `internal/localapi` tests annotated with `// spec: gui-local-api/snapshot-row-exposes-prerequisite-states-and-target-row-identities` and `// spec: gui-local-api/snapshot-row-sanitizes-prerequisite-text-and-redacts-hint-credentials`.

## 3. Desktop GUI presentation and navigation

- [ ] 3.1 Update `gui/src/ResourceList.vue` to render inline `Req` and `Unmet req` badges beside the Resource name.
- [ ] 3.2 Update `gui/src/Inspector.vue` to render **Requires** and **Required by** sections, plain-text redacted hints, and keyboard-accessible jump controls when `rowId` is present.
- [ ] 3.3 Update `gui/src/WorkspaceView.vue` to handle `selectRow(rowId)` by revealing any filtered or folded target row, selecting it, and scrolling it into view.
- [ ] 3.4 Update `gui/src/fixtures.ts`, `gui/preview/scenarios.ts`, and `gui/src/style.css` for light and dark themes.

## 4. GUI verification and archive

- [ ] 4.1 Add Vitest component tests and real-core Playwright tests proving badges, inspector sections, clickable jump navigation, and non-interactive unmet entries, annotated with `// spec: gui-shell/implied-and-unmet-rows-display-inline-prerequisite-badges`, `// spec: gui-shell/inspector-displays-requires-and-required-by-sections`, and `// spec: gui-shell/clicking-a-prerequisite-or-dependent-jumps-to-that-resource`.
- [ ] 4.2 Run `make spec-check`, `make validate`, `cd gui && ./node_modules/.bin/vue-tsc --noEmit && ./node_modules/.bin/vitest run`, and Playwright GUI specs (`tests/drift.spec.ts` and the new prerequisite spec).
- [ ] 4.3 Run `openspec archive gui-resource-prerequisites --yes` as the final commit of the implementation PR.
