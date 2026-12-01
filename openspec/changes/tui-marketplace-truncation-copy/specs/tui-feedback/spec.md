## ADDED Requirements

### Requirement: Explicit Marketplace search truncation feedback

When a free-text Marketplace search is truncated at the page limit, the TUI SHALL display explicit shown-of-total match guidance prompting the user to refine the search instead of `Marketplace: <n> limited`, and SHALL list each truncated Marketplace endpoint with its counts and refinement hint in the diagnostics overlay (`e`). Truncation SHALL NOT mark snapshot health or drift as failed.

#### Scenario: Truncated search displays explicit match counts and refinement hint

- **WHEN** a free-text Marketplace search returns 50 items out of 142 total matches
- **THEN** the TUI MUST display explicit shown-of-total guidance prompting the user to refine the search rather than `Marketplace: 1 limited`
- **AND** opening diagnostics with `e` MUST list the truncated endpoint with shown/total counts and refinement guidance

#### Scenario: Truncation remains non-error and bounded at minimum width

- **WHEN** a truncated search renders at 50×12 or alongside a healthy in-sync snapshot
- **THEN** the footer MUST keep palette, help, and quit hints within physical bounds
- **AND** snapshot drift MUST remain unaffected and no hard error state SHALL be raised
