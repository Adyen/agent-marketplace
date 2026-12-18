## ADDED Requirements

### Requirement: Factory plugin droid tools retain their source semantics

For both `factory-plugin` packages and packages resolved through `factory-marketplace`, inspection and sync SHALL interpret droid tool declarations as Factory declarations and apply the existing harness target tool and security policies.

#### Scenario: Documented Factory plugin tool IDs

- **WHEN** a plugin droid explicitly selects `Read`, `Grep`, `Glob`, `LS`, `Create`, `Edit`, `ApplyPatch`, `Execute`, `FetchUrl` or `WebSearch`, individually or in a valid list
- **THEN** Factory inspection MUST report no unknown-tool blocker for those names and sync MUST preserve the selected IDs without granting additional tools
- **AND** a reviewer selecting only `Read`, `Grep`, `Glob` and `LS` MUST retain exactly those four tools on Factory

#### Scenario: Factory plugin read-only category

- **WHEN** a plugin droid declares `tools: read-only`
- **THEN** Factory inspection MUST recognize the category and sync MUST emit `tools: read-only` rather than a tool list
- **AND** Devin MUST report `subagent.security-restriction-unsupported` and suppress the droid rather than grant default tools

#### Scenario: Unknown Factory plugin tool remains blocked

- **WHEN** a plugin droid declares `tools: [Read, UnknownTool]`
- **THEN** Factory inspection and sync MUST report `subagent.factory.tool-unknown` and MUST NOT emit the droid with a partial list, defaults or the unknown ID

#### Scenario: Explicit Factory plugin lists retain Devin translation policy

- **WHEN** a plugin reviewer selects `Read`, `Grep`, `Glob` and `LS` for delivery to Devin
- **THEN** Devin MUST retain the `subagent.devin.tool-unknown` warning and omit the unmappable `allowed-tools` list rather than invent a mapping for `LS`
- **AND** the same reviewer selecting only `Read`, `Grep` and `Glob` MUST receive `read`, `grep` and `glob` without that warning
