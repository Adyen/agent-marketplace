## 1. Implementation

- [ ] 1.1 Add a read-only pipeline helper to enumerate built-in and locally configured/cached target profiles and load one by target ID.
- [ ] 1.2 Implement `agent-marketplace target list [--json]` and `agent-marketplace target show <target-id> [--json]`.

## 2. Tests and Docs

- [ ] 2.1 Add annotated command tests covering `target list`, `target show herdr-app`, `--json` output, unknown target refusal, and strict read-only/offline behavior.
- [ ] 2.2 Register `target list`, `target list --json`, `target show`, and `target show --json` in `docs_contract_test.go`.
- [ ] 2.3 Update `site/docs/reference/cli.md` and run `make spec-check && make validate && make validate-e2e`.
