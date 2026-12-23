## ADDED Requirements

### Requirement: Target-profile packages and profiles work from Git and local-directory sources

Consumers SHALL be able to select, approve, enable, sync, verify, and retire target-profile packages from Git registries and local-directory sources in v4 configuration, using built-in, Git, or local profiles without requiring a hosted Marketplace. Git sources MUST pin exact commits in acquisition locks, and all place safety invariants (interactive approval, containment, unowned collision refusal, and durable ownership state) MUST apply.

#### Scenario: Local-directory target package deploys with built-in profile after approval

- **WHEN** a user configures a local-directory source containing a curated `herdr-app.mod/night-light` package, approves `herdr-app`, enables `herdr-app`, and runs `agent-marketplace sync`
- **THEN** `sync` MUST place the package files into the approved `herdr-app` root and commit ownership records without requiring a hosted Marketplace

#### Scenario: Git registry target package pins in acquisition lock and deploys after approval

- **WHEN** a user configures a Git registry source containing a curated `herdr-app.mod/night-light` package, approves and enables `herdr-app`, and runs `agent-marketplace sync`
- **THEN** `sync` MUST pin the Git commit in the layer's v2 acquisition lock and place the package files into the approved root with full ownership tracking

#### Scenario: Unapproved or colliding Git and local target packages still fail closed

- **WHEN** a Git or local target-profile package targets an unapproved root or collides with an unowned file
- **THEN** `sync` MUST skip the unapproved target or refuse the collision without overwriting unowned bytes or bypassing approval
