## ADDED Requirements

### Requirement: Register-mode host commands enforce executable digest pinning and safe argument substitution

Before executing any register-mode host command (`inventory`, `register`, or `unregister`), the engine SHALL re-verify that the approved host executable's canonical absolute path and SHA-256 digest match the recorded approval receipt, pass literal argv elements without shell expansion, require `{id}` and `{path}` to be standalone argv elements, and reject any option-like or unsafe registration ID before staging or execution.

#### Scenario: Register-mode execution refuses altered executable or option-like registration ID
- **WHEN** a register-mode sync encounters either an altered host executable digest or a package declaring an option-like registration ID
- **THEN** the engine MUST refuse before invoking any host process and MUST leave host registrations and durable ownership unchanged
