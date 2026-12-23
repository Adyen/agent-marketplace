## 1. Source-bound exclusions

- [x] Add a config regression proving exact scoped exclusions remain in the ordered decision stream without populating legacy selectors.
- [x] Add resolver coverage for exact and source-wide exclusions across directory and Git sources, required requests, source/ref/sibling-root mismatches, repository and personal-local scope, and a later include override.
- [x] Add an annotated E2E case for a local organization Place package excluded by user configuration; verify ordinary resources and `sync --check` remain correct.
- [x] Add the `DirectPlaceRequestExcluded` predicate and apply it before direct source reads without changing profile selection or admission.

## 2. Direct register refusal

- [x] Add an annotated E2E case for directory and Git register packages; prove `sync` and `sync --check` refuse before host invocation, target writes, ownership publication, or registration generation changes.
- [x] Refuse direct register packages after `LoadPackage` and before requirements or publication, without changing hosted register behavior.
- [x] Document the supported hosted path and direct-source refusal in the CLI reference.

## 3. Target-scoped TUI collision inspection

- [x] Add target-local inspection warnings and preserve complete hosted collision evidence when a direct package fails to load.
- [x] Exclude aggregate fragments and packages with no regular files from whole-file collision planning.
- [x] Extend the existing Herdr real-terminal journey with aggregate and partial-inspection cases; update its README description.

## 4. Verification and archive

- [x] Run focused package and E2E regressions, then the specified TUI, OpenSpec, validate, E2E, and public-site gates.
- [x] Run `openspec archive target-profile-direct-review-compatibility --yes`.
