## ADDED Requirements

### Requirement: Scoped metadata survives an oversized evidence archive
The opted-in Place search, latest resource, and exact revision responses SHALL retain metadata and evidence available without the archive when the evidence archive exceeds the existing artifact byte ceiling. Archive-backed manual setup MUST be omitted in that case. Archive download limits and refusals remain unchanged.

#### Scenario: Oversized evidence archive does not block scoped metadata
- **WHEN** an opted-in metadata request encounters a Place archive above the current configured artifact byte ceiling
- **THEN** the response retains the resource and available published evidence but omits the archive-backed setup notes
