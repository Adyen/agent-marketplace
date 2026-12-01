## ADDED Requirements

### Requirement: Framed Marketplace risk-consent dialog with explicit finding summary

When a prepared Marketplace installation requires risk acceptance for security findings, the TUI SHALL render a bounded modal frame stating the finding count and reason, a scrollable sanitized findings preview, and explicit `[Y] Install` and `[N] Cancel` controls inside the frame across 50×12, 80×24, and 120×34. Pressing `y` SHALL commit the prepared plan; `n` or `esc` SHALL cancel with no writes.

#### Scenario: Consent modal leads with finding summary and in-modal controls

- **WHEN** a user installs a Marketplace resource whose verified plan has security findings at 50×12, 80×24, or 120×34
- **THEN** the TUI MUST render a framed modal stating the finding count and confirmation reason, a scrollable findings preview, and explicit `y` Install / `n` Cancel controls inside the modal frame
- **AND** pressing `n` or `esc` MUST cancel with no writes while pressing `y` MUST commit that exact prepared plan
