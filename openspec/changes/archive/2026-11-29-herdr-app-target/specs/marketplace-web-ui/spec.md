# Marketplace Web UI Specification Delta

## ADDED Requirements

### Requirement: Host package pages present published evidence only
Marketplace browse and resource detail views for host target packages SHALL display only published package evidence—such as target profile revision, declared host version observations, named check scope, manual setup notes, prerequisites, and security assessment findings—and SHALL NEVER present local machine paths, local executable discovery, local verification outcomes, or functional readiness claims.

#### Scenario: Published host package detail omits local readiness claims
- **WHEN** a user views a published `herdr-app` package in the Marketplace web browse or detail UI
- **THEN** the page renders published target profile metadata, declared manual setup, prerequisites, and security assessment findings clearly labeled as published evidence
- **AND** the page contains no local target root path, local executable detection, local check status, or ready-to-run badge

#### Scenario: Unverified kind or assessment warning stays visible in Marketplace web UI
- **WHEN** a published host package has no configured host check (such as `herdr-app/theme`) or carries an assessment warning (such as an executable script finding)
- **THEN** the Marketplace web UI displays the unverified/not-configured check state and the published security finding without collapsing them into a passing status
