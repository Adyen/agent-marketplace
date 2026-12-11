# Proposal: isolate-invalid-collections-and-log-build-cause

## Why
In production, a single `COLLECTION.yaml` in `awesome-ai` referencing an external `registry:` member aborted `ingest.BuildRegistryRevision` for the entire registry, freezing indexing of 520 valid resources and 21 valid collections for days. Unlike malformed skills/commands and unavailable-hook collections, author-invalid collections currently fail the entire registry revision build. Worse, `pkg/marketplace/worker/managed.go` discards the underlying error from `BuildRegistryRevisionWithAdvisory` and `ReuseStoredArchives` behind the generic `artifact_verification/scheduled` cause, making fatal build failures opaque in worker logs and `/api/v1/admin/attempts`.

## What Changes
- Isolate author-invalid collections in `pkg/marketplace/ingest/ingest.go` (external `registry`/`ref`, missing member, unknown child collection, cycle, unavailable hook, or rejected leaves) by skipping only the invalid collection (and any parent collection depending on it), logging a structured `WARN` and recording a `RootDiagnostic` (`marketplace.ingest.invalid-collection`) that names the failing collection, while continuing to publish all valid resources and collections.
- Preserve fatal failures for internal integrity, manifest encode/verify, inspection projection, and context cancellation/deadline errors so corrupted publications are never silently dropped.
- Surface a bounded, sanitized build/verification cause in `pkg/marketplace/worker/managed.go` (both in the worker `WARN` log and in `ManagedRefreshFailure.Cause` exposed on `/api/v1/admin/attempts`) when `BuildRegistryRevisionWithAdvisory` or `ReuseStoredArchives` fails, scrubbing credentials, URLs with auth, temp paths, and raw command output.
- Add spec-tagged Go tests in `pkg/marketplace/ingest/` and `pkg/marketplace/worker/` proving collection isolation, parent-collection propagation, fatal integrity preservation, and sanitized/secret-free build failure reporting.

## Impact
- **Code:** `pkg/marketplace/ingest/ingest.go` (plus sentinel error for author-invalid collections), `pkg/marketplace/worker/managed.go`, and their unit tests.
- **Specs:** `openspec/specs/marketplace-publication/spec.md`.
- **Non-goals:** Supporting cross-registry/external-ref collections, editing `awesome-ai`, or changing static-mode worker metrics/alerts.

## Release note

For managed registry refreshes, worker warnings and admin attempt records now distinguish revision build failures from stored archive reuse failures without exposing the underlying error text.
