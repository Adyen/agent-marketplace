# Change: Expose `required_by` on revision-by-digest detail and UI

## Why

The revision-by-digest endpoint (`GET /api/v1/resources/{registry}/{kind}/{name}/revisions/{digest}`) currently omits `required_by`, and the revision-by-digest web page (`/r/{registry}/{kind}/{name}/revisions/{digest}`) hides the `Required by` pane even when viewing the same resource as the latest page (`/r/{registry}/{kind}/{name}/`). Both pages should present the same `Requires` and `Required by` split-pane view.

## What Changes

- Populate `required_by` on `GET /api/v1/resources/{registry}/{kind}/{name}/revisions/{digest}` using the same visible, in-scope current-head dependent resolution as the latest resource detail endpoint, while continuing to omit `requires` and `required_by` on search and revision-list responses.
- Render both the `Requires` and `Required by` split panes on revision-by-digest web pages whenever `requires` is present, matching the latest resource detail page.
- Update OpenAPI, generated TypeScript API definitions, and HTTP API reference documentation to reflect `required_by` on revision-by-digest responses.

## Impact

- Affected specs: `marketplace-api`, `marketplace-web-ui`
- Affected code: `pkg/marketplace/api/server.go`, `pkg/marketplace/api/availability.go`, `pkg/marketplace/api/requires_test.go`, `web/app/components/ResourceDetailView.vue`, `web/app/pages/r/[registry]/[kind]/[name]/revisions/[revision].vue`, `web/app/assets/css/main.css`, `web/app/generated/api.d.ts`, `web/tests/`, `api/openapi.yaml`, `site/docs/reference/marketplace-http-api.md`

## Release note

Revision-by-digest API responses (`GET /api/v1/resources/{registry}/{kind}/{name}/revisions/{digest}`) now include `required_by`, and revision-specific pages in the Marketplace web UI display both the `Requires` and `Required by` panes.
