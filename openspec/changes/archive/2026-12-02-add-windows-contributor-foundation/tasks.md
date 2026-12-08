## 1. Contributor contract

- [x] 1.1 Update engineering standards, contributor/PR guidance, README and install-page wording to distinguish source contribution from supported downloads. Document prerequisites, command, current scope, failure diagnostics and how to add a package/witness.
- [x] 1.2 Seed the parity evidence record from the design; distinguish tested behavior, open gaps and release approval. Identify which CLI and GUI deliverables remain unavailable. Review the contribution checklist against the filesystem follow-up without importing it.

## 2. Native validation

- [x] 2.1 Implement the native PowerShell entry point, package/witness declaration and baseline, capturing failures and toolchain/platform details.
- [ ] 2.1a Run the documented command in a clean native Windows checkout.
- [x] 2.2 Add stable read-only CI for PR, merge group and main, with no conditional skip, secrets or binary upload, and workflow assertions for its wiring and existing gates.
- [x] 2.3 Bind `a-fork-contribution-gets-native-feedback`, `the-merge-candidate-is-checked` and `a-contributor-reproduces-the-supported-test-slice` with behavioral/workflow tests.
- [ ] 2.3a Supply an actual native hosted run alongside the repository-level regression checks.
- [x] 2.4 Bind `an-incomplete-run-cannot-certify-a-contribution` and `a-port-extends-rather-than-replaces-evidence` with positive and negative witness controls, including missing, skipped, failed, wrong-package and truncated events and nonzero producer exit.
- [ ] 2.4a Confirm cancellation cannot produce a green hosted status and the previous baseline still executes.

## 3. Distribution boundary

- [x] 3.1 Bind `green-native-ci-does-not-expand-downloads` and `unapproved-payload-is-refused-before-upload` with exact-set positive and negative fixtures and workflow guard assertions.
- [x] 3.2 Bind `incomplete-parity-blocks-promotion` using a release-policy regression; document human sign-off, zero-open-gap evidence and separate release-enablement review.

## 4. Acceptance and rollout

- [x] 4.1 Focused witness/workflow/release tests, lint, build, shellcheck and E2E passed; no binary was published for verification.
- [ ] 4.1a Run native Windows validation and verify actual package/witness names in hosted logs.
- [ ] 4.1b `make validate-full` failed when `internal/localapi` test temporary-directory cleanup found a non-empty directory; the isolated failing test passed on rerun. TUI QA did not execute.
- [x] 4.1c `make spec-check` passed: 88 items validated, 1,849 scenarios traced and archived-change audit passed.
- [x] 4.2 Document maintainer ruleset instructions and the #1125 admission follow-up.
- [ ] 4.2a Record rollout evidence; once the check is available on both PRs and merge queues, verify ruleset enforcement before relying on it. Coordinate #1125 rebase, overlap resolution and native admission evidence.
- [x] 4.3 `openspec archive add-windows-contributor-foundation --yes`
