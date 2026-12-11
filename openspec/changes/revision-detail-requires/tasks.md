# Tasks

- [x] Populate `dto.Requires` in `handleResourceRevision` while omitting `dto.RequiredBy`
- [x] Add backend tests covering revision-by-digest `requires` (indexed latest, indexed historical, unindexed, and absence of `required_by`)
- [x] Update `ResourceDetailView.vue`, `revisions/[revision].vue`, and `main.css` to render the `Requires` pane without `Required by` on revision-by-digest pages
- [x] Add frontend unit/component tests and E2E mock/test coverage for revision-by-digest `Requires`
- [x] Update `api/openapi.yaml` and `site/docs/reference/marketplace-http-api.md`
- [x] Run `make spec-check`, Go tests, web tests, and `make validate`
