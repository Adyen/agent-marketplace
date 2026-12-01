## 1. Contributor contract

- [ ] 1.1 Update engineering standards, contributor/PR guidance, README and install-page wording to distinguish source contribution from supported downloads. Document prerequisites, command, current scope, failure diagnostics and how to add a package/witness.
- [ ] 1.2 Seed the parity evidence record from the design; distinguish tested behavior, open gaps and release approval. Identify which CLI and GUI deliverables remain unavailable. Review the contribution checklist against the filesystem follow-up without importing it.

## 2. Native validation

- [ ] 2.1 Implement the single native PowerShell entry point, explicit package/witness declaration and non-empty baseline. Capture build/test/checker failures, native OS/architecture and toolchain; run the documented command in a clean checkout.
- [ ] 2.2 Add stable read-only CI for PR, merge group and main, with no conditional skip, secrets or binary upload. Prove architecture, minimum permissions, event wiring and unchanged Unix gates.
- [ ] 2.3 Bind `a-fork-contribution-gets-native-feedback`, `the-merge-candidate-is-checked` and `a-contributor-reproduces-the-supported-test-slice` with `// spec: windows-contributor-foundation/<slug>` annotations in behavioral/workflow tests. Supply an actual native hosted run alongside the repository-level regression checks.
- [ ] 2.4 Bind `an-incomplete-run-cannot-certify-a-contribution` and `a-port-extends-rather-than-replaces-evidence`: passing positive control; missing/renamed witness, skipped required behavior, failed package/build, duplicate name from another package, truncated stream and nonzero process even after passing events. Confirm cancellation cannot produce a green status and the previous baseline still executes.

## 3. Distribution boundary

- [ ] 3.1 Bind `green-native-ci-does-not-expand-downloads` and `unapproved-payload-is-refused-before-upload`. Test the exact supported final asset set as a positive control; inject an extra Windows CLI at initial build, a late archive/installer, missing supported asset and extra checksum entry. Verify rejection happens before upload and existing integrity checks still run. Check that Windows source jobs cannot publish artifacts.
- [ ] 3.2 Bind `incomplete-parity-blocks-promotion` using a release-policy regression proving green contribution CI cannot change the approved release set. Document human sign-off, the zero-open-gap evidence requirement, and separate release-enablement review; never substitute a mock approval or a numeric pass rate for that decision.

## 4. Acceptance and rollout

- [ ] 4.1 Run focused witness/workflow/release tests, native Windows run, repository validation and `make spec-check`; verify actual package/witness names in logs. Preserve existing macOS/Linux and release gates. Do not publish a binary for verification.
- [ ] 4.2 Record rollout evidence and maintainer ruleset instructions; once the check is available on both PRs and merge queues, verify enforcement before relying on it. Coordinate #1125 rebase, overlap resolution and native admission evidence as follow-up work, not implementation in this change.
- [ ] 4.3 `openspec archive add-windows-contributor-foundation --yes`
