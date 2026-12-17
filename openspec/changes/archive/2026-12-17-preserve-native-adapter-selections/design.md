## Decisions

Check adapter-scoped package locators when the source and includes are available together. The resolver sees only approved profiles, so it cannot distinguish an invalid request from pending consent by inspecting that subset.

Keep registry-level bindings with the native roots in the existing managed snapshot. Use the same registry for checkout and assessment in preview and refresh. Validate drafts with the operator rules. Continue to resolve the exact profile at indexing time, and keep deployment credentials and explicit per-resource pins separate.

## Compatibility

The optional map does not change the representation of existing registries without native bindings. No automatic conversion, new storage system or admin UI changes.
