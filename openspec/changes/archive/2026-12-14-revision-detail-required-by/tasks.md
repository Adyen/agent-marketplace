# Tasks

- [x] Populate `required_by` in `handleResourceRevision` and update `resourceRevisionDTO` comment, OpenAPI schema, generated TypeScript types, and HTTP API reference docs.
- [x] Update Go tests in `pkg/marketplace/api/requires_test.go` to prove `required_by` on revision-by-digest responses (including non-latest revisions and unindexed visibility rules).
- [x] Remove `:show-required-by="false"` from `revisions/[revision].vue`, remove the `showRequiredBy` prop and single-column CSS rule from `ResourceDetailView.vue` and `main.css`, and update web component and E2E tests.
- [x] Validate Go tests, web unit/component tests, lint, and `make spec-check`.
- [x] Run `openspec archive revision-detail-required-by --yes`.
