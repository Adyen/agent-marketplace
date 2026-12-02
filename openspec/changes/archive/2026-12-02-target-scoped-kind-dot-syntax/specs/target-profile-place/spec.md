## ADDED Requirements

### Requirement: Human-facing scoped kind locators use dot syntax without percent-encoding

Human-facing configuration locators and CLI arguments SHALL represent a target-profile scoped kind as `<target-id>.<local-kind>` (for example `tools/herdr-app.mod/night-light` and `herdr-app.mod/night-light`) rather than URL-encoded `%2F`. Any percent-encoding required for HTTP URL paths MUST remain strictly inside the HTTP transport layer. Unscoped built-in resource kinds MUST remain unchanged.

#### Scenario: Consumer config and CLI accept dot-separated scoped kinds without percent-encoding

- **WHEN** a user selects `tools/herdr-app.mod/night-light` in v4 configuration and runs `agent-marketplace target verify herdr-app.mod/night-light --installation <id>`
- **THEN** the CLI MUST parse the scoped kind as target `herdr-app` and local kind `mod` without requiring `%2F`, and encode any HTTP transport path internally

#### Scenario: Malformed or percent-encoded human-facing scoped kind refuses clearly

- **WHEN** a user supplies a malformed scoped kind token or literal `%2F` in a human-facing locator or CLI argument
- **THEN** the command MUST refuse with a diagnostic naming the expected `<target-id>.<local-kind>` format
