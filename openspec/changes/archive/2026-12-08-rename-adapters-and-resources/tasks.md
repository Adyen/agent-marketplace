# Tasks

- [x] 1.1 Create OpenSpec change `rename-adapters-and-resources` with full spec deltas
- [x] 2.1 Update core Go contracts (`nameutil`, `targetprofile`, `config`, `lockfile`, `ownership`, `marketplace`, `pipeline`) to `adapter` and `resource` schemas, paths, and statuses
- [x] 2.2 Implement `adapter` and `resource` CLI commands, human-readable `adapter trust [--enable]` prompt, `adapter list` resource counts, and inferred installation IDs for `resource verify` and `adapter retire`
- [x] 2.3 Update OpenAPI (`api/openapi.yaml`), regenerate `web/app/generated/api.d.ts`, and update `web/` UI and tests
- [x] 2.4 Update TUI (`internal/tui/place_view.go`) and TUI QA journeys (`tools/tui-qa/`)
- [x] 2.5 Update unit, command, and E2E tests, including `// spec:` annotations for all new and modified scenarios
- [x] 2.6 Update `site/docs/`, `skills/`, and `openspec/config.yaml` glossary
- [x] 2.7 Run validation gates (`make validate`, `make spec-check`, `web` tests, `make validate-e2e`, `make tui-qa`) and `openspec archive rename-adapters-and-resources --yes`
