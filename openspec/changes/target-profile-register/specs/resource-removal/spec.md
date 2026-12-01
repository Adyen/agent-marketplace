## ADDED Requirements

### Requirement: Register-mode deselection and retirement preserve unowned host registrations

Deselecting a register-mode package or retiring a recorded installation SHALL invoke `unregister` only when live host inventory confirms the exact recorded owned generation path, and SHALL commit removal only after live inventory confirms exact absence. Target disable or profile removal MUST NOT implicitly unregister existing installations.

#### Scenario: Register-mode deselection refuses when live inventory path no longer matches owned generation
- **WHEN** a register-mode package is deselected after an external tool replaced its host registration with a different path
- **THEN** `sync` MUST refuse to invoke `unregister` and MUST preserve the external host registration untouched
