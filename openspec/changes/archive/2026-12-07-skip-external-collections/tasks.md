## Implementation

- [x] Add the `marketplace-publication/reindex-publishes-valid-content-beside-an-unsupported-external-member` boundary witness in `e2e/serve_test.go`, proving independent content publishes and all directly/dependently affected collections are absent with diagnostics.
- [x] Add ingest witnesses in `pkg/marketplace/ingest/ingest_test.go` for the non-fatal root diagnostic and `ErrNoValidResources` when external-member omissions leave no resources.
- [x] Add a typed external-member error and skip only that error during collection resolution, recording the warning and diagnostic per omitted collection.
- [x] Run the focused E2E and ingest tests, the last-good-revision regression tests, `make validate`, and `make spec-check`.

## Out of Scope

- Managed refresh failure reporting and other author-invalid collection cases.
