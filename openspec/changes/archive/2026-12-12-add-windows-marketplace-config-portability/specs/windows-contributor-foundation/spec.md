## MODIFIED Requirements

### Requirement: Reproducible incremental scope

Contributors SHALL have a documented native source-validation command and a reviewable declaration of the behaviors it covers. CI and that local command MUST use the same coverage. Newly claimed behavior MUST add native execution evidence in the same contribution without weakening existing Windows, macOS or Linux coverage. Success MUST NOT assert parity for untested capabilities or imply that a full executable is available.

#### Scenario: A contributor reproduces the supported test slice

- **WHEN** a contributor follows the documented steps from a clean Windows source checkout with the stated prerequisites
- **THEN** they can run the declared checks without an installed Agent Marketplace binary, WSL or private services
- **AND** can distinguish what passed from what is not yet covered

#### Scenario: A port extends rather than replaces evidence

- **WHEN** a contribution claims an additional Windows behavior
- **THEN** acceptance requires a native witness for that behavior alongside the existing required witnesses
- **AND** a blanket skip, allow-failure result or a passing build alone cannot establish the claim

#### Scenario: Administration secret resolution runs on native Windows

- **WHEN** native Windows tests resolve an OIDC session secret from an environment variable or a bounded regular file
- **THEN** the expected secret bytes are returned
- **AND** missing or undersized environment secrets and oversized secret files are rejected
