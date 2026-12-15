# Design: Expose `requires` on revision-by-digest detail

## Context

`AssessedResourceRevision.Requires` is already stored per revision in the metadata store and returned by `s.meta.GetResourceRevision`. `Server.resourceRequires(ctx, rev)` already takes an `AssessedResourceRevision` and resolves each stored prerequisite against current-head occurrences and caller visibility.

`required_by`, by contrast, is a current-head resource-level dependent graph rather than a property of a historical revision digest. Leaving `required_by` omitted on revision-by-digest responses keeps revision-specific responses accurate without misleading users on older digests.

## Decisions

1. **API (`handleResourceRevision`)**:
   - Call `s.resourceRequires(r.Context(), rev)` on the fetched revision and set `dto.Requires = requires`.
   - Keep `dto.RequiredBy` unset (`nil`) on revision-by-digest responses.
   - Keep `requires` and `required_by` omitted on search and revision-list responses.
2. **Web UI (`ResourceDetailView.vue` and `revisions/[revision].vue`)**:
   - Add an optional `showRequiredBy` boolean prop (default `true`) to `ResourceDetailView.vue` and pass `:show-required-by="false"` from `revisions/[revision].vue`.
   - When `hasPrerequisiteData` is true and `showRequiredBy` is false, render only the `Requires` pane using a single-column modifier class (`.marketplace-record__relations--single`) so there is no empty second column or stray divider border.
   - Preserve the existing `Required by` unknown-dependents copy on latest resource pages when `requires` is present and `required_by` is absent.
