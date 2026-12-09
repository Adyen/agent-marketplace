## 1. Collection isolation in ingest

- [x] 1.1 Add `ErrInvalidCollection` in `pkg/marketplace/ingest/ingest.go` and wrap author-invalid collection errors (external registry/ref, missing member, unknown child collection, cycle) in `resolveCollection`.
- [x] 1.2 Skip collections failing with `ErrInvalidCollection` (alongside `ErrHookSupportUnsafe` and rejected-leaf collections), emitting a structured `WARN` and `RootDiagnostic` (`code=marketplace.ingest.invalid-collection`) naming the failing collection, while keeping internal integrity/encode/verify/cancellation errors fatal.
- [x] 1.3 Add spec-tagged tests in `pkg/marketplace/ingest/` covering external registry/ref, missing member, cycle, parent-of-invalid-child, and fatal cancellation/integrity errors.

## 2. Sanitized managed build failure reporting

- [x] 2.1 Add a bounded sanitization helper and typed cause wrapper for `ErrManagedRefresh` in `pkg/marketplace/worker/managed.go` so `BuildRegistryRevisionWithAdvisory` and `ReuseStoredArchives` failures preserve a safe, concise diagnostic cause under `artifact_verification/<op>`.
- [x] 2.2 Add spec-tagged tests in `pkg/marketplace/worker/` proving the sanitized cause appears in both the worker `WARN` log and persisted attempt record on `/api/v1/admin/attempts` while stripping tokens, URL credentials, temp paths, and multiline output.

## 3. Validation & archive

- [ ] 3.1 Run `make validate` and `make spec-check`, and archive `isolate-invalid-collections-and-log-build-cause` before final merge.
