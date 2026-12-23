## ADDED Requirements

### Requirement: Built-in Herdr app profile delivers owned entries into keys.json and programs.json

The built-in `herdr-app` profile SHALL declare `keys` (`keys.json`, `on_edit: cede`, containers `global`, `terminal`, `layout:*`, `mod:*`) and `programs` (`programs.json`, `on_edit: restore`, container `programs`) JSON aggregates, add `herdr-app/icons` and fragment-only `herdr-app/shortcuts` kinds, and permit optional `keys` fragments on `mod` and `layout`. Unkeyed lists (`shells`, `interpreters`) MUST remain unmanaged.

#### Scenario: Herdr icons and shortcuts merge without disturbing unkeyed program lists
- **WHEN** a user syncs a `herdr-app/icons` package with a `programs.json` fragment and a fragment-only `herdr-app/shortcuts` package with a `keys.json` fragment alongside existing `shells` and `interpreters` lists in `programs.json`
- **THEN** Agent Marketplace MUST place icon files under `icons/`, merge owned `programs` and `keys` entries into `programs.json` and `keys.json`, and leave `shells`, `interpreters`, and unrelated unmanaged entries untouched

#### Scenario: First Herdr keys.json mutation emits a one-time host-behavior warning
- **WHEN** Agent Marketplace creates or mutates `keys.json` under an approved `herdr-app` root for the first time
- **THEN** `sync` MUST emit a one-time diagnostic warning explaining that Herdr App treats a modified `keys.json` as user-owned for future default shortcuts
- **AND** subsequent syncs against the same root MUST NOT repeat that warning
