## Context

Mirror registry ingestion resolves each collection and its includes against the current registry snapshot. A member with an external registry or ref is unsupported and must not be fetched, but today its error aborts the entire revision before independent valid resources can be published.

## Goals and Non-Goals

**Goals**

- Recognize only the external registry/ref resolution error as skippable.
- Omit the affected collection and every collection whose resolution depends on it.
- Attribute one structured warning and non-fatal diagnostic to each omitted collection.
- Preserve independent content and the existing refusal when all resources are skipped.

**Non-Goals**

- Skip or sanitize other author-invalid collection cases, including missing members and cycles.
- Change managed refresh failure reporting.
- Fetch external registries or refs.

## Decisions

- Use an unexported sentinel error for the unsupported external member case and match it with `errors.Is`. This keeps the skip boundary typed and prevents message-based relaxation of unrelated failures.
- Propagate that sentinel through collection includes. At the per-collection publication boundary, omit the current collection, log the stable diagnostic code and collection identity, and append a non-fatal `RootDiagnostic`.
- Carry the collection source root into that diagnostic even when resolution fails.
- Mark omissions in the existing skipped-resource accounting so a revision with no remaining resources returns `ErrNoValidResources`; the existing publication guard then preserves the last good publication.

## Risks / Trade-offs

- Multiple parent collections may each report the same underlying unsupported member in their reason text. Each collection is still separately identified in the warning and diagnostic, as required.
- The diagnostic uses the collection's source root and a stable code, while the reason is based on the typed unsupported-member error and does not disclose external URL/ref values.
