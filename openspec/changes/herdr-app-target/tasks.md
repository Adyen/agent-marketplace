# Tasks: Curated Herdr App Target Delivery

## 1. Built-in `herdr-app` Profile and Generic Fixtures
- [ ] Add the built-in macOS/Linux `herdr-app` target profile (`mod`, `layout`, `theme`, `host.shipped`, `checks.initial-load`, `version_probe`, permitted `support_files`) on the existing place engine.
- [ ] Add generic, personal-name-free curation fixtures (`pane-switcher`, `link-opener`, `workspace-bundle`, `queue-board`, `midnight-theme`) with zero private credentials or machine-specific paths.
- [ ] Add annotated Go tests in `pkg/marketplace/ingest/herdr_app_target_test.go` (`TestHerdrAppSourceShapesAndShippedNameRefusal`, `TestKnownIncompletePackagesRequireCurationRepair`) proving all `herdr-app-target` curation, shipped-name, collision, and incomplete-package refusal scenarios.

## 2. Host-Scoped Prerequisites in Curation Sidecars
- [ ] Accept host-scoped kinds (e.g., `herdr-app/mod`) in curation sidecar `metadata.requires` across ingestion, resolution, CLI, TUI, and Marketplace under existing prerequisite semantics.
- [ ] Add annotated Go tests proving sidecar host-scoped prerequisites are accepted, reported when unmet, and kept distinct from placement and manual setup.

## 3. CLI, `target verify`, and TUI Presentation
- [ ] Extend CLI `status` and TUI target/package inspection views to display `manual_setup`, unmet `requires`, verification scope/result, host version status, drift, and runtime-evidence limits separately.
- [ ] Update `target verify` to probe and record approved `version_probe` status consistently with `sync`.
- [ ] Add annotated Go test `internal/config/herdr_app_presentation_test.go` (`TestPlacementSetupRequirementAndRuntimeEvidenceAreDistinct`) and command tests for `target verify` host-version consistency and theme `target.place.check-unavailable`.
- [ ] Add real-terminal TUI QA journey `tools/tui-qa/tests/herdr-app-place.spec.ts` covering target selection, approval status, package status, and collision remediation, and list it in `tools/tui-qa/README.md`.

## 4. Marketplace Web UI Published-Evidence Presentation
- [ ] Update Marketplace web browse and resource detail components to render published host-package evidence only (profile revision, declared host observations, check scope/not-configured state, manual setup, prerequisites, security findings) without local paths or readiness claims.
- [ ] Add Vitest test `web/tests/target-profile-evidence.spec.ts` (`TestPublishedEvidenceDoesNotClaimLocalReadiness`) covering published evidence, unverified themes, and warning states.

## 5. Verification and Archive
- [ ] Run focused Go witnesses, web Vitest check, `make tui-qa-check`, `make tui-qa`, `make spec-check`, `make validate`, and applicable Marketplace/E2E gates.
- [ ] Run `openspec archive herdr-app-target --yes` as the final commit of the implementation pull request targeting `feat/target-profiles`.
