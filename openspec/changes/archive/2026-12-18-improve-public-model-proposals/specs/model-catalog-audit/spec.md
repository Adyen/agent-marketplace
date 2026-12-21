## ADDED Requirements

### Requirement: Public Devin family leads are advisory

Discovery SHALL distinguish third-party Devin family leads from those backed by an explicit Devin CLI release. Neither SHALL authorize catalog writes or count as an exact inventory.

#### Scenario: Devin release corroborates a family

- **WHEN** a public aggregate lists an absent family and its matching official release announces CLI availability
- **THEN** the proposal links both sources for review without adding a native model or reasoning variant

#### Scenario: Unconfirmed Devin family

- **WHEN** no matching CLI release is confirmed
- **THEN** the aggregate alone remains a manual lead and cannot make discovery succeed without a usable inventory

### Requirement: Catalog proposals foreground additions

Proposals SHALL identify changed models and harnesses, link evidence and distinguish mapped reasoning from unverified reasoning. Publication SHALL validate model conversion before pushing.

#### Scenario: Mixed proposal separates review findings

- **WHEN** a proposal contains additions and missing observations
- **THEN** a descriptive heading and evidence table precede collapsed warnings, empty sections are omitted and generated YAML contains no review instructions

#### Scenario: Publication validates conversion and uses the proposal title

- **WHEN** a bot creates or updates a catalog review
- **THEN** it uses the generated title and publishes only after offline conversion checks pass
