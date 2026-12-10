# Tasks

## 1. Regression witnesses

- [x] 1.1 Add annotated workflow and release-payload witnesses; run the focused Go command and confirm the workflow and payload regressions fail.

## 2. Release workflow and payload

- [x] 2.1 Restrict the six GUI distribution jobs to selected pull-request and merge-queue events, remove GUI dependencies and assembly steps from tagged releases, and verify with the focused `tools/ci-plan` tests.
- [x] 2.2 Restrict the release payload checker to the four existing CLI binaries and strict checksum ledger, remove the obsolete CLI comparator, and verify with the focused `tools/gui-release-check` tests.
- [x] 2.3 Keep package-matrix checks for CI, retag their witnesses, update install and release-note guidance, and verify `gui-linux-native-events`, local package targets, and GUI updater code remain unchanged.

## 3. Verification

- [x] 3.1 Run `make validate TEST_PACKAGES='./tools/ci-plan ./tools/gui-release-check ./scripts'`, `openspec validate remove-gui-packaging --strict`, and `git diff --check`.

## 4. Archive

- [x] 4.1 Archive with `openspec archive remove-gui-packaging --yes` after verification.
