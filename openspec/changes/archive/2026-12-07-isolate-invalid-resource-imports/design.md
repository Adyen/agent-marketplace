## Context

See `proposal.md` for the motivation. Collection discovery currently returns a single error for any malformed manifest, and ingest treats several authoring errors in collection graphs as registry-level failures. Existing source-boundary refusals and artifact validation errors protect different integrity boundaries and must remain fatal.

## Goals / Non-Goals

**Goals**

- Keep current collection discovery callers strict while allowing Marketplace ingest to isolate only recognized manifest parse failures.
- Skip whole collections with invalid member declarations or unresolved, unsupported, or cyclic references, including dependent collections.
- Retain safe source paths and fixed reason strings in structured warnings and non-fatal diagnostics.
- Preserve refusal when no resources remain and keep cancellation, source-boundary, registry, and internal integrity failures fatal.

**Non-Goals**

- Change policy-rejected resource or assessment semantics.
- Relax registry root, acquisition, source-boundary, I/O, artifact, or inspection checks.
- Modify managed refresh failure reporting or unrelated worker behavior.

## Decisions

- Extract the existing strict discovery bodies into private helpers with an optional invalid-manifest callback. The exported strict APIs call those helpers without a callback; a new additive API supplies one. Only oversize, YAML parse, and missing-name errors produced after a safe file read receive the private typed error. Filesystem and source-refusal errors remain ordinary fatal errors.
- Process each discovered collection separately through `EntriesFromCollections`. If its member kind is unsupported, discard that collection's partial converted entries and report a fixed reason, so a partial member list cannot be published.
- Validate the manifest skeleton derived from each collection IR before resolving it. Treat only known authoring failures—invalid metadata/member declarations, missing includes or members, external references, unsafe hook dependencies, and cycles—as typed skippable errors. Keep build, inspection, encoding, and published-graph integrity failures fatal.
- Centralize warning and `RootDiagnostic` creation in one helper. Use the collection source path and fixed safe reasons rather than raw parse or conversion errors.
- Check the ingestion context during recursive resolution and again before the no-valid-resources refusal, so cancellation cannot be converted into a successful partial result or the all-invalid sentinel.

## Risks / Trade-offs

- A dependent collection may receive a diagnostic for the same invalid child that is reported directly. Each affected collection is independently omitted and identified.
- The additive discovery handler intentionally classifies only three parse failures. New authoring parse cases remain fatal until explicitly classified with safe reasons and tests.
- [Boundary regression] An overly broad error classification could hide source or internal failures → Match a private sentinel only at the listed authoring validation sites and retain strict API tests for source-boundary refusals.
