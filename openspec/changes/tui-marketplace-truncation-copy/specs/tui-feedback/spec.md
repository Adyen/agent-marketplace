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

## MODIFIED Requirements

### Requirement: Discoverable footer actions
The resource list footer SHALL show the command palette, help and quit hints at every supported width, alongside status segments and active operations; the palette hint MAY use a shorter label to fit. While errors are present, the error count and the errors, reload and quit hints SHALL take precedence, followed by the palette and help hints as space allows. The errors hint SHALL be offered while the errors view has an error, warning, discovery error, or Marketplace search truncation to show, and only then, matching the palette's errors action; pending drift alone SHALL NOT offer it. Other segments SHALL be dropped whole, lowest priority first, when space runs out. While search input is focused, the footer SHALL show how to apply and cancel the query and how to quit at every supported width.

#### Scenario: Narrow footer with status
- **WHEN** the list renders at 50, 80 or 120 columns with warnings, Marketplace health segments or an active operation
- **THEN** the palette, help and quit hints remain visible and no hint is cut mid-word

#### Scenario: Errors hint only with diagnostics
- **WHEN** the list has pending drift alone
- **THEN** the footer MUST NOT offer the errors hint, and the palette MUST NOT offer the errors action
- **AND** once a warning is present, both MUST offer it
