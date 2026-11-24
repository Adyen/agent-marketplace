# Tasks

## 1. Red-first behavior witnesses

- [x] 1.1 Add failing, spec-annotated API/store tests for `review-one-source-resource`, including the source identity, current findings/action status, authorized actions, and refused, unauthorized, or stale review with unchanged state; verify with focused `pkg/marketplace/api` tests that fail only for the missing behavior, not compilation or fixture errors.
- [x] 1.2 Add failing, spec-annotated real-server public API and consumer tests for `accept-only-the-reviewed-risks` and `changed-evidence-warns-again`; exercise direct and collection installs, both acquisition modes, unchanged refresh/timestamp changes, changed content and changed findings with identical bytes, visible raw findings, and independent blocks; verify the actual Marketplace server and consumer path fail before implementation.
- [x] 1.3 Add failing, spec-annotated real-server consumer tests for `reject-until-lifted` and `lift-without-forcing-allow`; cover direct and collection installs, newer revisions, operator exposure, mirror and index-only acquisition, unchanged config/locks/harness files on refusal, and unaffected siblings and same-named resources in another Registry ID; verify using the actual install pipeline and Marketplace metadata store.
- [ ] 1.4 Add a red-first Playwright browser journey annotated for its covered scenarios and backed by the actual Marketplace server, admin API, and metadata store, not `mockAdmin`, intercepted moderation responses, or fabricated status. Review and accept, observe changed-evidence warning, reject and lift, and exercise a collection containing the rejected resource plus an unaffected member; verify stale/error actions leave the visible state unchanged; leave config, lock, and harness assertions to the real consumer witness in 1.3.

## 2. Persist moderation and publish API contracts

- [x] 2.1 Add a separate durable per-coordinate moderation record and atomic expected-evidence updates in the Marketplace metadata store; verify identity isolation, rejection across revisions, current-evidence comparison, and unchanged state on stale/refused writes with store tests.
- [x] 2.2 Add authorized admin read/action endpoints and versioned wire contracts for resource findings, action status, reviewed evidence, and stale-action refusal; verify HTTP authorization, conflict, and OpenAPI contract tests against the real handler.
- [x] 2.3 Regenerate and extend the web/API client types and methods for the moderation contracts; verify generated API drift with `node scripts/generate-api.mjs --check` from `web/` and client contract tests.

## 3. Enforce current moderation during installation

- [x] 3.1 Apply per-coordinate rejection in authoritative availability before operator exposure can permit installation, and expose matching risk-acceptance state without changing assessment findings or policy outcomes; verify availability tests preserve license, revocation, withdrawal, and policy blocks.
- [x] 3.2 Revalidate current Marketplace evidence at install commit and check every collection member independently for direct, mirror, and index-only acquisition; refuse before config/lock publication or harness writes if any member is rejected, and suppress only the matching accepted security warning; verify with the red-first consumer tests and byte-for-byte no-partial-write assertions.

## 4. Implement and prove the admin review journey

- [ ] 4.1 Extend the existing admin registry resource/findings view to identify kind/name, findings, and action status and provide accept, reject, and lift actions with explicit stale/refusal errors; verify component tests and the API-backed admin journey.
- [ ] 4.2 Complete the real-server Playwright journey, including an unaffected collection member and unchanged state on stale/error outcomes; verify it passes without mocked admin/resource/collection responses and is not skipped.

## 5. Integration and archive

- [ ] 5.1 Run focused API and consumer tests, the service-backed browser journey, `make validate`, `make validate-e2e`, `go run ./tools/specaudit trace`, API drift checks, and `openspec validate moderate-source-resources --strict`; verify all five spec witnesses execute and pass without skips.
- [ ] 5.2 Run `openspec archive moderate-source-resources --yes` only after implementation, review, and all preceding witnesses pass in the same pull request; verify the archive command succeeds and `openspec status --change moderate-source-resources` no longer reports an active change.
