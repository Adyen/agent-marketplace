## ADDED Requirements

### Requirement: Direct Place selections respect machine-scope exclusions
A direct Git or directory Place package selection SHALL follow existing v4 source-bound exclusion precedence. A matching user exclusion MAY suppress an optional organization package selection from the same source location; exclusions MUST NOT suppress required selections or let repository or personal-local configuration affect machine Place delivery.

#### Scenario: User exclusions suppress optional matching direct packages
- **WHEN** a user configuration excludes a direct Git or directory Place package selected by an organization group from the matching source
- **THEN** sync MUST omit the optional package and retain a required selection
- **AND** exclusions from repository or personal-local configuration MUST NOT suppress the machine selection

### Requirement: Direct package delivery is limited to Place kinds
For enabled targets with an approved profile, sync and sync --check SHALL refuse a package selected directly from Git or a directory when the profile declares its kind as register-delivered. Hosted Marketplace register delivery remains unchanged.

#### Scenario: Direct register packages refuse sync and check
- **WHEN** an enabled and approved profile declares a register kind selected from a direct Git or directory source
- **THEN** sync and sync --check MUST report target.place.direct-register-unsupported without invoking the target host or publishing the registration

### Requirement: Direct source TUI collision inspection preserves available evidence
A direct package inspection failure MUST warn for the affected target without discarding whole-file collision evidence for unrelated targets with complete inputs. An aggregate fragment MUST NOT be reported as a whole-file destination collision; ownership of entries in a shared document does not claim the whole document.

#### Scenario: Missing direct package preserves unrelated collision guidance
- **WHEN** an approved target's direct package cannot be loaded and another approved target has complete inputs with an occupied unowned whole-file destination
- **THEN** the TUI MUST show the failed target's warning and the other target's non-destructive collision guidance

#### Scenario: Direct aggregate fragments are not whole-file collisions
- **WHEN** the TUI inspects a direct package that contributes entries to an existing shared aggregate
- **THEN** it MUST NOT label the shared document an unowned whole-file collision solely because it exists
