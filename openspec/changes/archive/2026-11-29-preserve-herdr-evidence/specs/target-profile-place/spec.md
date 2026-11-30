## ADDED Requirements

### Requirement: Post-commit prerequisite reporting does not gate sync
If a reporting-only read cannot establish prerequisites after a Place root has committed successfully, sync SHALL warn that prerequisite evidence is unavailable for that target. It MUST NOT infer satisfaction or absence from the failure. The warning SHALL NOT stop independent sync work. Existing admission, commit, cancellation, and verification identity checks remain unchanged.

#### Scenario: Unavailable post-commit prerequisite evidence does not stop sync
- **GIVEN** a Place target has committed successfully
- **WHEN** its advisory prerequisite evidence cannot be read
- **THEN** sync reports a target-specific evidence warning and continues independent work without undoing placement
