## ADDED Requirements

### Requirement: Progressive browse uses larger continuations

The TUI SHALL keep the first unfiltered browse request at 50 items and use larger continuation limits up to 1000 within response bounds without changing interactive search limits.

#### Scenario: First page stays usable during a larger continuation

- **WHEN** a stable endpoint serves 520 distinct resources within response bounds and honors requested limits
- **THEN** the first 50 MUST be navigable while the remaining 470 load in one further request, preserving selection, order and deduplication

#### Scenario: Interrupted continuation cannot replace accepted inventory

- **WHEN** a later page fails, exceeds response bounds or arrives after cancellation or reload
- **THEN** accepted rows for the active configuration MUST remain usable and stale results MUST NOT overwrite newer inventory or restore removed endpoints
