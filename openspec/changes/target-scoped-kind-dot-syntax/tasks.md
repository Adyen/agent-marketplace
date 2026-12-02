## 1. Implementation

- [ ] 1.1 Update scoped-kind parsing and formatting helpers in `pkg/marketplace/nameutil/` to use `<target-id>.<local-kind>` for human-facing locators and CLI tokens while keeping HTTP route encoding in the transport layer.
- [ ] 1.2 Update `cmd/agent-marketplace/target.go` (`target verify`), config selectors, and status/list displays to accept and render `<target-id>.<local-kind>`.

## 2. Tests and Docs

- [ ] 2.1 Add annotated unit and command tests covering dot-separated scoped kinds, malformed/%2F refusal diagnostics, and HTTP transport encoding isolation.
- [ ] 2.2 Update `site/docs/how-to/approve-and-deploy-a-place-target.md`, `site/docs/reference/cli.md`, and `site/docs/reference/marketplace-resource-locators.md`.
- [ ] 2.3 Run `make spec-check && make validate && make validate-e2e`.
