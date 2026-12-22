## ADDED Requirements

### Requirement: Public discovery distinguishes partial from absent coverage

Nightly discovery SHALL use only credential-free public evidence for exact native identifiers, preferring official structured inventories, then versioned upstream evidence, public CLI listings and finally explicit documentation identifiers. It SHALL report coverage by source without treating drift as execution failure.

#### Scenario: Cursor unavailable alongside usable inventories

- **WHEN** Cursor only offers display names or requires login but another harness supplies exact IDs
- **THEN** report Cursor as unknown with a warning and process the usable inventory without vendor credentials or guessed identifiers
- **AND** missing observations SHALL NOT retire models

#### Scenario: No usable inventory

- **WHEN** all inventories are unavailable or unparseable even if documentation loads
- **THEN** fail discovery visibly and publish no branch or PR

#### Scenario: No actionable additions

- **WHEN** successful discovery finds only existing IDs or ambiguous mappings
- **THEN** finish successfully without publication and report ambiguous candidates for manual review

### Requirement: Documentation review is independent

The monitor SHALL report documentation changes separately without updating reviewed baselines or gating model proposals.

#### Scenario: Repeated documentation drift

- **WHEN** documentation drift recurs across nights
- **THEN** create or update one tracking issue without duplicate issues or catalog edits
- **AND** documentation drift or unavailable pages SHALL NOT prevent proposals from usable inventories

## MODIFIED Requirements

### Requirement: Nightly publication requires catalog changes

The nightly proposal workflow SHALL publish a branch and create or update a
pull request only for validated catalog additions and only on a new or bot-controlled branch. Evidence-only
findings SHALL remain visible in job summaries and the audit artifact.

#### Scenario: Nightly proposals require catalog changes

- **WHEN** a nightly proposal contains documentation-only drift, manual-only
  candidates, or only baseline file changes
- **THEN** the workflow SHALL NOT publish a proposal branch or create a pull request
- **AND** it SHALL retain the evidence alert in the job summary
- **BUT WHEN** a validated proposal adds a model catalog entry and publication is not under human control
- **THEN** the workflow SHALL publish the catalog change and create its review PR
- **AND** it SHALL commit only catalog files

#### Scenario: Invalid proposal or failed publication

- **WHEN** offline validation fails
- **THEN** fail before any branch or PR write
- **BUT WHEN** publication of a valid proposal fails
- **THEN** report failure rather than successful completion

#### Scenario: Closed or merged review leaves a branch

- **WHEN** validated additions are ready and only closed or merged reviews exist
- **THEN** publish a fresh branch and PR without changing old branches even if human-edited

#### Scenario: Active review changes ownership

- **WHEN** validated additions arrive for an open automation PR still controlled by the bot
- **THEN** update that review without creating a duplicate
- **BUT WHEN** a human has edited the branch
- **THEN** preserve it and report the handoff without publishing a competing PR

### Requirement: Cursor CLI output supplies the Cursor model inventory

Scheduled discovery SHALL NOT require an authenticated Cursor CLI or run a login-dependent listing. When CLI evidence is supplied for offline review, `check` SHALL use the model identifiers parsed from the `<id> - <display name>` lines that follow an `Available models` header line (matched case-insensitively, with an optional trailing colon) as the `cursor-models` inventory. Lines before that header SHALL be ignored. For that offline check, missing, empty, or unparseable output, including output without the header or without any `<id> - <display name>` line after it, SHALL report `source.inventory-unparsed` for `cursor-models`.

#### Scenario: Cursor CLI output lists model identifiers

- **WHEN** `check` receives Cursor CLI output with `<id> - <display name>` lines after an `Available models` header
- **THEN** the `cursor-models` inventory SHALL contain those identifiers and the audit SHALL compare them with `cursor.yaml`

#### Scenario: Cursor CLI output is missing or unauthenticated

- **WHEN** `check` receives no Cursor CLI output, or output without any `<id> - <display name>` line after an `Available models` header
- **THEN** the audit SHALL report `source.inventory-unparsed` for `cursor-models`

#### Scenario: Cursor CLI diagnostic lines before the header are ignored

- **WHEN** `check` receives Cursor CLI output with `<id> - <display name>`-shaped diagnostic lines such as `error - Authentication required` or `1 - Getting started` before the `Available models` header
- **THEN** the `cursor-models` inventory SHALL contain only the identifiers listed after the header
- **AND** the audit SHALL NOT report those diagnostic lines as models

#### Scenario: Cursor documentation is unparseable but CLI output parses

- **WHEN** the Cursor model documentation cannot be parsed and `check` receives Cursor CLI output that yields a `cursor-models` inventory
- **THEN** the audit SHALL report `source.parse-failed` for `cursor-models` with status `unknown`
- **AND** the audit SHALL NOT report `source.inventory-unparsed` for `cursor-models`
- **AND** the audit SHALL compare the CLI identifiers with `cursor.yaml`
