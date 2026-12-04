## ADDED Requirements

### Requirement: Prerequisite jumps dismiss the narrow inspector overlay

A successful prerequisite or dependent jump from the Details overlay SHALL dismiss the overlay before focusing the target Resource. A docked Details inspector SHALL remain open.

#### Scenario: Prerequisite jump dismisses the narrow inspector overlay

- **WHEN** a user activates a prerequisite jump in the narrow Details overlay
- **THEN** the overlay and its scrim MUST close
- **AND** the revealed target Resource row MUST be selected, focused, and in view
