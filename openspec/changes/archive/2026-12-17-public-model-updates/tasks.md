## 1. Discovery and monitoring

- [x] 1.1 Add failing offline regressions for partial and total outages, no-op discovery and repeated documentation drift. Bind every new or modified scenario with `// spec:` annotations, preserving offline Cursor witnesses.
- [x] 1.2 Review each harness's public sources, isolate exact inventory observations and remove scheduled login-dependent discovery. Report unknown sources without suppressing usable evidence.
- [x] 1.3 Separate documentation reporting and update one tracking issue without baseline changes. Verify job permission boundaries and independence.

## 2. Publication

- [x] 2.1 Exercise closed, merged, open bot-owned and human-edited reviews, head races, invalid diffs and failed publication using simulated GitHub operations.
- [x] 2.2 Route valid reports to proposal generation, validate before publishing and protect human branches. Update workflow contract tests.

## 3. Verification

- [x] 3.1 Run focused audit, workflow and model policy tests, `make validate` and `make spec-check`. Capture actual outcomes for the reviewed flows.
- [x] 3.2 `openspec archive public-model-updates --yes`
