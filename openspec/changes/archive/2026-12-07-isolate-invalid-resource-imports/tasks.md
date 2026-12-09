## Implementation

- [x] Add tagged E2E coverage for independent valid content beside malformed resources and collections, invalid dependency graphs, unsupported member kinds, and dependent collections; observe the prior implementation fail before production changes.
- [x] Add strict-versus-partial collection-discovery tests, including safe parse reasons and source-boundary refusal.
- [x] Add ingest unit coverage for safe diagnostics, all-invalid refusal, and cancellation; remove the redundant collection-cycle unit witness covered at the CLI boundary.
- [x] Implement typed collection-manifest parse isolation and per-collection conversion in Marketplace ingest.
- [x] Run focused collection/ingest tests, `make validate`, `make validate-e2e`, and strict validation of this OpenSpec change.

## Out of Scope

- Policy-rejected assessment semantics.
- Registry-level and source-boundary failures, internal integrity failures, and cancellation.
- Managed refresh failure reporting and unrelated worker behavior.
