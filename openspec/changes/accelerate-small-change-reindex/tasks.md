# Tasks

## 1. Establish the baseline

- [ ] 1.1 Add a reproducible `make reindex-performance` runner and a test annotated `// spec: marketplace-source-observation/one-edited-skill-in-ten-indexed-registries`. Fail on skipped or missing trials, stale output or a single missed threshold. Show that baseline against itself fails the time gate.
- [ ] 1.2 Pilot the real command and profile phase costs. Record fixture, revisions, hardware, toolchain and timing methodology.

## 2. Reduce measured costs

- [ ] 2.1 Add regressions for changed inputs, unchanged manual refresh, concurrent coalescing, integrity failures, placeholder backfill and partial failures preserving last-good content while continuing other targets.
- [ ] 2.2 Optimize the measured bottlenecks without bypassing refresh, authority, publication or completion checks. Run focused worker and command tests and existing TestServeReindex cases.

## 3. Prove the result

- [ ] 3.1 Run `make reindex-performance` and retain all five pairs, minimum speedup, publication comparisons and separate cold and unchanged timings. Stop and report evidence if the goal is missed.
- [ ] 3.2 Run `make validate`, `make validate-e2e` and `make spec-check`. Verify the release note against the results.
- [ ] 3.3 Run `openspec archive accelerate-small-change-reindex --yes` in the same pull request as the implementation.
