## ADDED Requirements

### Requirement: Adapter resources are excluded from harness catalog selection and synced by mutating commands

Harness catalog selection (`catalog.SelectedResources`) SHALL ignore adapter-scoped resource requests (`<adapter-id>.<kind>/<name>`) and `adapter` requests rather than emitting unknown harness selections, including when a source mixes harness resources and adapter resources or runs outside place sync. Post-mutation sync paths (`update`, `install`, `remove`) and update selection/preview resolution SHALL enable adapter sync so enabled trusted adapters materialize their selected resources without spurious `unknown "<name>" was selected but not found` warnings.

#### Scenario: Mixed source omits adapter-scoped selections from harness catalog resolution

- **WHEN** a v4 source declares both harness resource includes (such as `skill/<name>`) and adapter-scoped resource includes (such as `herdr-app.mod/<name>`)
- **THEN** harness catalog selection MUST return only the harness resources and MUST NOT emit an `unknown` resource selection for the adapter-scoped entries

#### Scenario: Update syncs enabled trusted adapters without unknown selection warnings

- **WHEN** `agent-marketplace update` runs with an enabled, trusted adapter and selected adapter resources from a local directory source
- **THEN** `update` MUST materialize the selected adapter resources through adapter sync and MUST NOT emit `unknown "<name>" was selected but not found` warnings
