## ADDED Requirements

### Requirement: Windows compiler builds without enabling pruning

The harness compiler package SHALL support native Windows source builds and preserve the existing in-memory conversion contract. On Windows, SDK materialization requests that enable stale-output pruning, including sync write mode, MUST return an unsupported-platform error before creating or modifying output, even when requested as a dry run. This does not claim Windows materialization parity.

#### Scenario: Windows in-memory conversion preserves expected artifacts

- **WHEN** native Windows Go tests convert a valid Devin converted-command skill in memory
- **THEN** the compiler returns the expected artifact path and exact bytes without error diagnostics

#### Scenario: Windows pruning requests refuse before output mutation

- **WHEN** native Windows callers request SDK materialization with explicit stale pruning or sync write mode
- **THEN** the operation returns an unsupported-platform error without creating a missing output root, changing existing bytes, or leaving staging entries
