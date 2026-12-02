## 1. Implementation

- [ ] 1.1 Update `PreviewLocalPlaceImport` to accept any existing local directory for read-only dry-run previews without relaxing `target approve` or `sync` root admission.
- [ ] 1.2 Ensure unowned collision detection and read-only guarantees still apply when previewing a directory outside `allowed_bases`.

## 2. Tests and Docs

- [ ] 2.1 Add annotated command tests in `cmd/agent-marketplace/target_dry_run_test.go` covering dry-run preview in a directory outside `allowed_bases` (both clean claim and unowned collision) and non-existent destination refusal.
- [ ] 2.2 Verify `target approve` and `sync` still refuse roots outside `allowed_bases`.
- [ ] 2.3 Update `site/docs/reference/cli.md` and run `make spec-check && make validate && make validate-e2e`.
