## ADDED Requirements

### Requirement: Prerequisite toggle feedback fits the notification strip

Prerequisite feedback from an accepted toggle SHALL preserve its order and SHALL wait for a notification slot when the strip is full. It MUST NOT raise the existing visible notification limit.

#### Scenario: Prerequisite toggle feedback continues after notifications expire

- **WHEN** one toggle produces more prerequisite notices than fit in the notification strip
- **THEN** the TUI MUST show the first notices without exceeding the existing visible limit
- **AND** as visible notices expire, it MUST show the remaining prerequisite notices in order
