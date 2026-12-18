## 1. Prove the missing flow

- [x] 1.1 Add failing tests with a nested Factory catalog, mixed resources, malformed sibling and changed package. Bind every new or modified scenario with `// spec: <capability-path>/<scenario-slug>` and verify retained annotations.
- [x] 1.2 Add real hosted CLI lifecycle and browser witnesses, including rejection, ownership, unavailable commands and same-name filtering.

## 2. Deliver plugin packages

- [x] 2.1 Extend the API vocabulary, generated clients, catalog refresh, package integrity and analysis. Verify compatibility with non-plugin resources and older capability responses.
- [x] 2.2 Implement hosted CLI search, install, locked reuse, update and removal using existing policy and delivery paths. Test tampering and revocation before writes.
- [ ] 2.3 Add web filter, results, revision inventory and truthful installation controls. Document the workflow and compatibility. Capture actual before/after evidence separately from the mockup.

## 3. Verify and archive

- [ ] 3.1 Run `make validate`, `make validate-e2e`, `pnpm --dir web run check`, `pnpm --dir web run test:e2e` and `make spec-check` in a clean delivery checkout. Verify required tests execute rather than skip.
- [ ] 3.2 Run `openspec archive host-factory-plugins --yes` as the final commit of the implementation pull request.
