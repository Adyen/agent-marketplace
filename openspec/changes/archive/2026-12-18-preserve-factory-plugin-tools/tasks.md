## 1. Reproduce and fix

- [x] 1.1 Add failing direct and catalog plugin tests for the four scenarios, with `// spec: plugin-packages/<scenario-slug>` annotations. Exercise inspect and sync with isolated reviewer fixtures and assert diagnostics and actual files.
- [x] 1.2 Preserve Factory tool provenance and read-only semantics, validating unknown names before native pass-through. Check absent and empty lists, existing locks, ordinary droids and non-Factory plugin regressions.
- [x] 1.3 Verify all ten IDs and update the catalog-backed reference and author guidance; distinguish categories, hook-only names and Devin limitations.

## 2. Verify and archive

- [x] 2.1 Run focused harness and CLI witnesses, `make catalog-check`, `make validate`, `make validate-e2e` and `make spec-check` in the isolated delivery checkout.
- [x] 2.2 Run `openspec archive preserve-factory-plugin-tools --yes` as the final commit in the implementation pull request.
