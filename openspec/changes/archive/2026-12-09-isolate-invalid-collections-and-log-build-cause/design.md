# Design: isolate-invalid-collections-and-log-build-cause

## Author-invalid collection isolation (`pkg/marketplace/ingest/ingest.go`)
Introduce a typed/sentinel error `ErrInvalidCollection` in `pkg/marketplace/ingest`:
- Wrap author-authored collection validation errors in `resolveCollection` with `ErrInvalidCollection`:
  - member referencing an external `registry` or `ref`
  - member not found in registry
  - unknown included/child collection
  - collection inclusion cycle
- Keep internal/integrity/lifecycle errors unwrapped (and therefore fatal):
  - manifest decode/verify/encode failures
  - inspection projection failures
  - `buildResource` failures (other than rejected-leaf cases)
  - context cancellation / deadline exceeded
- In the collection resolution loop (`ingest.go:445-464`):
  - When `resolveCollection` returns `ErrInvalidCollection`, `ErrHookSupportUnsafe`, or rejected leaves:
    - Log `slog.Warn("skipping invalid collection", "code", "marketplace.ingest.invalid-collection", "registry", registry.ID, "collection", entry.Name, "err", err)` (or keep existing `marketplace.ingest.hook-support-unavailable` handling where applicable, always naming `collection`).
    - Append a `RootDiagnostic{Root: collectionRoot, Code: "marketplace.ingest.invalid-collection", Message: ...}` naming `entry.Name` and the safe reason.
    - Continue resolving and publishing all other valid resources and collections.
  - Because a parent collection calling `resolveChild` receives the child's `ErrInvalidCollection`, parent collections that depend on an invalid child are also cleanly skipped with their own diagnostic naming the parent collection.

## Sanitized managed build/verification failure cause (`pkg/marketplace/worker/managed.go`)
- Wrap build/reuse failures in `refreshManaged` with a typed sanitized cause carrier (wrapping `ErrManagedRefresh`) instead of discarding `err`:
  - `BuildRegistryRevisionWithAdvisory` failure -> stage `"registry revision build failed"` + sanitized detail.
  - `ReuseStoredArchives` failure -> stage `"stored archive reuse failed"` + sanitized detail.
- Sanitization rules (enforced by a dedicated helper, unit-tested against secrets/raw paths/command output):
  - Redact any URL userinfo / token-like patterns (`://user:pass@`, `Bearer ...`, `glpat-...`, `ghp_...`, etc.) and replace `/tmp/...` or absolute filesystem paths.
  - Collapse newlines/control characters to single spaces and truncate to a bounded length (e.g., 240 chars) so raw command output never enters logs or `ManagedRefreshFailure.Cause`.
  - Keep `failure_code` stable as `artifact_verification/<op>` (preserving existing classification on `/api/v1/admin/attempts`).
