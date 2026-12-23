## ADDED Requirements

### Requirement: Same-named hooks from different registries keep separate declarations

OpenCode hook declarations are one file per hook. When selected hooks from
different sources have the same installed name in one scope, synchronization
SHALL install every distinct hook. The first provider SHALL use the hook's name
as the file name. Each other provider SHALL add a key derived from its source,
separated by a character that resource names cannot contain. Declarations with
equal bytes SHALL be installed once.

#### Scenario: Same-named hooks from two registries both install

- **WHEN** two selected registries provide different hooks with the same name
  and sync runs for OpenCode
- **THEN** both hooks MUST be installed, each in its own declaration file
- **AND** a following `sync --check` MUST report no pending change

#### Scenario: Equal hooks from two registries install once

- **WHEN** the same-named hooks of two selected registries produce equal
  declarations
- **THEN** exactly one declaration MUST be installed

#### Scenario: Removing one provider keeps the other hook

- **WHEN** one of two providers of same-named hooks is deselected and sync runs
- **THEN** its hook MUST be removed and the other provider's hook MUST remain
  installed exactly once

#### Scenario: A refused provider leaves both installed hooks

- **WHEN** one of two installed same-named hooks changes to a form that
  OpenCode refuses
- **THEN** sync MUST keep that hook's installed declaration and the other
  provider's declaration
