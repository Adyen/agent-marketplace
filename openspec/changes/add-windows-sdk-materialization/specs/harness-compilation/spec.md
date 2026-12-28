## ADDED Requirements

### Requirement: Ordinary Windows SDK artifact publication preserves admitted output

On Windows, the SDK SHALL materialize ordinary artifacts in fail-if-exists and overwrite modes without stale pruning. At publication checks it MUST compare compatible filesystem identities and refuse an observed replacement. These checks do not exclude concurrent writers or guarantee detection of changes between checks.

#### Scenario: Windows SDK writes and updates artifacts without pruning

- **WHEN** a caller writes a compiled skill to an ordinary Windows output root and later runs overwrite mode on that artifact
- **THEN** both runs publish the expected artifact bytes, keep unrelated files, and leave no staging entry

#### Scenario: Windows SDK refuses a replaced artifact observed before publication

- **WHEN** a Windows artifact selected for overwrite is replaced after staging and before its identity is rechecked
- **THEN** publication returns a generation conflict, preserves both original and replacement bytes, and cleans its staging entry

### Requirement: SDK materialization refuses backslash artifact paths before writing

SDK Materialize MUST reject an artifact path that contains a backslash before writing any output. Artifact paths are slash-separated. A refused call MUST leave existing output unchanged and MUST leave no staging entry.

#### Scenario: SDK refuses a backslash artifact path before writing

- **WHEN** a caller materializes a slash-separated artifact together with an artifact path that contains a backslash
- **THEN** materialization fails, neither artifact is published, and no staging entry remains
