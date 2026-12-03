## 1. Regression coverage and implementation

- [x] Reproduce both unsafe save directions with `TestConfirmedPreferenceSavePreservesOtherSetting`.
- [x] Exclude previewed grouping during repair with `TestMalformedPreferenceRepairDoesNotAcceptGroupingPreview`.
- [x] Preserve fresh valid disk settings with `TestIndependentModelsSaveOnlyConfirmedPreference`.
- [x] Separate read refusal from explicit invalid-file repair in both save callers.
- [x] Prove the real-terminal `view-preferences-save` journey fails before the fix and passes afterward.

## 2. Documentation and verification

- [x] Document save failure, session-only changes, restart, preservation, and the palette action.
- [x] Run focused/full TUI tests, scoped validation, all terminal journeys, and docs build.
- [x] Validate the strict OpenSpec delta.
- [x] Compare grouping/layout save benchmarks and review the intended diff.
- [ ] Run full spec checks after archive.
- [ ] Archive this change after verification.
