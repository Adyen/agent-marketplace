## ADDED Requirements

### Requirement: Full-width adapter detail, drift-aware TUI sync, and actionable trust remediation

The TUI SHALL render adapter and adapter-resource full detail (`Enter`) across the full width with word wrapping and a visible `esc/q back` hint at 80×24, SHALL reflect adapter drift and pending adapter changes in the footer status and `s` sync action without auto-trusting adapters, SHALL display `agent-marketplace adapter trust <id> --enable` remediation in Warnings (`e`) for untrusted adapters, and SHALL avoid repeating the adapter ID prefix on child rows under an adapter subgroup.

#### Scenario: Full-width adapter detail, drift-triggered sync, and trust remediation in TUI

- **WHEN** a user opens full detail (`Enter`) on an adapter resource at 80×24, views an untrusted adapter's warning (`e`), and views a drifted or pending adapter resource in the list before pressing `s`
- **THEN** full detail SHALL render full-width with word wrapping and visible `esc/q back`, Warnings (`e`) SHALL direct the user to `agent-marketplace adapter trust <id> --enable`, child rows SHALL omit the redundant adapter ID prefix, and the footer SHALL show out-of-sync state so `s` triggers adapter sync without auto-trusting untrusted adapters
