## ADDED Requirements

### Requirement: Register-mode target packages install and upgrade through live-inventory-verified transitions

Installing or upgrading a `deliver: register` target-profile package SHALL stage an immutable package generation, verify the approved host executable digest, verify live host inventory matches the expected prior state (absent for install, exact recorded owned path for upgrade), journal the transition, invoke the declared `register` argv, and commit durable ownership only after live inventory confirms the exact desired generation path.

#### Scenario: Register-mode install and upgrade confirm exact generation path in live inventory
- **WHEN** a user installs and later upgrades a `deliver: register` package on an approved, enabled target
- **THEN** each transition MUST stage an immutable generation, verify live inventory before and after calling `register`, and commit durable ownership only when live inventory reports the exact desired canonical generation path
