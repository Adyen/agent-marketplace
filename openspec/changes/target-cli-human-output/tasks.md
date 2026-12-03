## 1. Implementation

- [x] 1.1 Add `--json` flag to `target dry-run` and emit 2-space indented `schema_version: 1` JSON when set.
- [x] 1.2 Implement human-readable summary formatting as the default output for `target dry-run` (covering valid and refused states).
- [x] 1.3 Ensure `target approve --json` emits indented JSON consistently.
- [x] 1.4 Keep the worker's last successful index metric stable across a stored timestamp round trip, with a deterministic regression.

## 2. Tests and Docs

- [x] 2.1 Update existing `target dry-run` tests to pass `--json` where asserting JSON structure, and add annotated tests for default human-readable output and indented `--json` output.
- [x] 2.2 Register `target dry-run --json` in `docs_contract_test.go`.
- [ ] 2.3 Update `site/docs/reference/cli.md` and `site/docs/tutorials/validate-your-first-target-package.md`, then run `make spec-check && make validate && make validate-e2e`.
