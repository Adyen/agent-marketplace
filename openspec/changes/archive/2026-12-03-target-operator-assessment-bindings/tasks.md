## 1. Implementation

- [x] 1.1 Extend `pkg/marketplace/config/` to parse and validate registry-level `target_profile_assessments` (`builtin:<target-id>` or registry-relative path).
- [x] 1.2 Update `pkg/marketplace/ingest/` to resolve exact profile identities from registry-level bindings during indexing while letting explicit `host_package_assessment_profiles` take precedence.

## 2. Tests and Docs

- [x] 2.1 Add annotated config, ingest, and E2E tests covering built-in bindings, registry-path bindings, explicit-override precedence, and fail-closed errors.
- [x] 2.2 Update `site/docs/tutorials/serve-your-first-target-package.md` and `site/docs/reference/marketplace-operator-configuration.md`, then run `make spec-check && make validate && make validate-e2e`.
