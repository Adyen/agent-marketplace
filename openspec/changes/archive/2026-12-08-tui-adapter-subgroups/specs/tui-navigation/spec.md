## ADDED Requirements

### Requirement: Adapters subgroup resources per adapter

Under the top-level `Adapters` section, the TUI resource list SHALL render one foldable subgroup header per adapter displaying the adapter ID and matching row count, with that adapter's status row and resource rows nested beneath it. Folding one adapter subgroup SHALL hide only that adapter's rows while leaving sibling adapters unchanged, folding `Adapters` SHALL hide all adapter subgroups, and search filtering SHALL show only adapters with matching rows while restoring pre-search fold state when the filter clears.

#### Scenario: Adapters subgroup resources per adapter with independent folding and search

- **WHEN** the TUI displays resources across multiple adapters, the user folds one adapter subgroup, searches for a resource belonging to that adapter, and clears the search
- **THEN** each adapter MUST appear as its own foldable subgroup nested under `Adapters` with its row count
- **AND** folding one adapter subgroup MUST hide only its rows while keeping sibling adapter subgroups expanded
- **AND** searching MUST show only adapters with matching rows and clearing the search MUST restore the pre-search fold state
