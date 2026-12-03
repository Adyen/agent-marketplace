# Spec Delta

## Purpose

This capability lets authorized Marketplace administrators review security findings and action one Resource coordinate without changing its siblings. It determines whether exact current evidence may be risk-accepted or whether new Marketplace installations are refused, while retaining independent assessment and policy controls.

## ADDED Requirements

### Requirement: Administrators review one source resource

The admin page and moderation operations MUST identify and act on one Resource coordinate using its Registry ID, resource kind, and name, and MUST condition each decision on the current reviewed Resource assessment.

#### Scenario: Review one source resource
- **GIVEN** a source resource with a current Resource assessment
- **WHEN** an authorized Marketplace admin opens that resource from the admin source page
- **THEN** the page MUST identify its kind and name and show its current security findings and action status
- **AND WHEN** the admin selects `Accept security risks` or `Reject resource` and the request is refused or the reviewed assessment is stale
- **THEN** the moderation state MUST remain unchanged and the page MUST NOT report success

### Requirement: Risk acceptance applies only to reviewed evidence

A risk acceptance MUST suppress only the security install warning for the same Resource coordinate when its reviewed content and semantic security findings are unchanged.

#### Scenario: Accept only the reviewed risks
- **GIVEN** a Resource coordinate has a recorded risk acceptance for its current content and security findings
- **WHEN** that resource is installed directly or as a member of a collection with identical reviewed content and security findings, including after an unchanged refresh
- **THEN** the matching resource's security install warning MUST be suppressed and its findings MUST remain visible without presenting the Resource assessment as a clean scan
- **AND** the acceptance MUST NOT bypass independent license, revocation, withdrawal, or policy blocks

### Requirement: Changed evidence requires a new risk review

A risk acceptance MUST match reviewed content and semantic security evidence rather than assessment timestamps, and MUST NOT apply after either reviewed content or security findings change.

#### Scenario: Changed evidence warns again
- **GIVEN** a Resource coordinate has a recorded risk acceptance
- **WHEN** its content changes, or its security findings change while its content bytes remain identical
- **THEN** the prior or stale acceptance MUST NOT suppress the new security install warning
- **AND** a timestamp-only change with identical content and security findings MUST NOT invalidate the acceptance

### Requirement: Rejection blocks new installation of one resource coordinate

A resource rejection MUST refuse new Marketplace installations of that Resource coordinate regardless of revision or operator exposure, without blocking other coordinates.

#### Scenario: Reject until lifted
- **GIVEN** an administrator has rejected a Resource coordinate
- **WHEN** a consumer installs it directly or through a collection, including a newer revision or one exposed by the operator
- **THEN** Marketplace MUST refuse the installation without partial configuration, lock, or harness writes
- **AND** the rejection MUST NOT affect source siblings or a resource with the same kind and name under another Registry ID

### Requirement: Lifting rejection restores normal availability

Lifting a resource rejection MUST clear only that rejection and restore the ordinary availability decision for the current Resource assessment and applicable policy.

#### Scenario: Lift without forcing allow
- **GIVEN** an administrator has rejected a Resource coordinate
- **WHEN** an authorized Marketplace admin lifts that rejection
- **THEN** new installation attempts MUST follow normal availability for the current Resource assessment
- **AND** lifting MUST NOT force an allow decision or bypass independent license, revocation, withdrawal, or policy blocks
