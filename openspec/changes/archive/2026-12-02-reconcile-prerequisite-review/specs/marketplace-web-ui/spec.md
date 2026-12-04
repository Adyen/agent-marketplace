## ADDED Requirements

### Requirement: Long resource relationship lists stay navigable

The latest resource page MUST NOT reject a valid prerequisite or dependent list because it exceeds the number of rows the page can render at once. A long list SHALL show one page of entries at a time, state the displayed range and total, and provide controls to reach every entry in response order. Paging one list MUST NOT change the other list or the prerequisite count in the installation note. Repeated prerequisite declarations MUST remain separate entries.

#### Scenario: Long relationship lists remain complete and reachable

- **WHEN** the latest detail response contains more valid prerequisites and dependents than fit on one page of each list
- **THEN** the page MUST render the first page of each list and state each displayed range and total
- **AND** the user MUST be able to page either list independently and reach its last entry
- **AND** the installation note, when shown, MUST count all prerequisite entries
