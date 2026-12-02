## 1. Implementation

- [ ] 1.1 Add `--json` flag to `target dry-run` and emit 2-space indented `schema_version: 1` JSON when set.
- [ ] 1.2 Implement human-readable summary formatting as the default output for `target dry-run` (covering valid and refused states).
- [ ] 1.3 Ensure `target approve --json` emits indented JSON consistently.

## 2. Tests and Docs

- [ ] 2.1 Update existing `target dry-run` tests to pass `--json` where asserting JSON structure, and add annotated tests for default human-readable output and indented `--json` output.
- [ ] 2.2 Register `target dry-run --json` in `docs_contract_test.go`.
- [ ] 2.3 Update `site/docs/reference/cli.md` and `site/docs/tutorials/validate-your-first-target-package.md`, then run `make spec-check && make validate && make validate-e2e`.
