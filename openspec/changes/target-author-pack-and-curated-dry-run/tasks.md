## 1. Implementation

- [x] 1.1 Add `--package <curated-dir>` mode to `target dry-run` (mutually exclusive with `--source`/`--import`), reusing `targetprofile.LoadPackage` and destination preview.
- [x] 1.2 Implement `agent-marketplace target pack --profile --source --import --out` writing `packages/<target>/<local-kind>/<name>/agent-marketplace.yaml` and byte-identical `payload/` atomically and failing closed if the directory exists.

## 2. Tests and Docs

- [x] 2.1 Add annotated command tests covering `target dry-run --package`, `target pack` round-trip, and refusal/no-partial-write cases.
- [x] 2.2 Register new commands and flags in `docs_contract_test.go`.
- [ ] 2.3 Update `site/docs/tutorials/validate-your-first-target-package.md` and `site/docs/reference/cli.md`, then run `make spec-check && make validate && make validate-e2e`.
