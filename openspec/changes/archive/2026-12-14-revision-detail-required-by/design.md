# Design: Expose `required_by` on revision-by-digest detail and UI

## Context

`Server.handleResourceRevision` already resolves `requires` for the requested revision, and `Server.resourceRequiredBy(ctx, rev.Coordinate)` already computes the visible, in-scope current-head dependents for a resource coordinate. Both the latest resource page and the revision-by-digest page render `ResourceDetailView.vue`.

## Decisions

1. **API (`handleResourceRevision`)**:
   - Call `s.resourceRequiredBy(r.Context(), rev.Coordinate)` alongside `s.resourceRequires(r.Context(), rev)` and assign `dto.RequiredBy = requiredBy`.
   - Keep `requires` and `required_by` omitted on search and revision-list responses.
2. **Web UI (`ResourceDetailView.vue`, `revisions/[revision].vue`, `main.css`)**:
   - Remove the `showRequiredBy` prop and single-column modifier so `ResourceDetailView` always renders both `Requires` and `Required by` split panes when `hasPrerequisiteData` is true, on both latest and revision-by-digest pages.
