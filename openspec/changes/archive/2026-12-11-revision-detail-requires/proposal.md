# Change: Expose `requires` on revision-by-digest detail

## Why

The Marketplace revision-by-digest endpoint (`GET /api/v1/resources/{registry}/{kind}/{name}/revisions/{digest}`) omits `requires` even though prerequisite declarations are stored per revision and the latest resource detail endpoint already returns them. As a result, visiting a revision-specific URL (`/r/{registry}/{kind}/{name}/revisions/{digest}`) hides the `Requires` pane and prerequisite install note even when the revision is indexed and declares prerequisites.

## What Changes

- Populate `requires` (using the existing current-head resolution and visibility rules) on `GET /api/v1/resources/{registry}/{kind}/{name}/revisions/{digest}` whenever the requested revision is indexed, while continuing to omit `required_by` on revision-by-digest responses and omitting both fields on search and revision-list responses.
- Render the `Requires` pane (and existing prerequisite install note) on revision-by-digest web pages without showing the `Required by` pane, so revision pages do not falsely claim dependents are unindexed.
- Update OpenAPI and HTTP API reference documentation to describe `requires` on both latest and revision-by-digest responses.

## Impact

- Affected specs: `marketplace-api`, `marketplace-web-ui`
- Affected code: `pkg/marketplace/api/server.go`, `pkg/marketplace/api/requires_test.go`, `web/app/components/ResourceDetailView.vue`, `web/app/pages/r/[registry]/[kind]/[name]/revisions/[revision].vue`, `web/app/assets/css/main.css`, `web/tests/`, `api/openapi.yaml`, `site/docs/reference/marketplace-http-api.md`

## Release note

Revision-by-digest API responses (`GET /api/v1/resources/{registry}/{kind}/{name}/revisions/{digest}`) now include `requires` for indexed revisions, and revision-specific pages in the Marketplace web UI display the `Requires` pane and prerequisite install note.
