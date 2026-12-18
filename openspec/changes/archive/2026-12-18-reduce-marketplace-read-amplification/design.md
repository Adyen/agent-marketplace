# Design

## Context

Search validates and sorts matching revisions before slicing. Manifest checks and reverse relationships multiply SQL work. Fast search failures alone do not establish cancellation, nor does slower configuration authority establish pool exhaustion.

## Goals / Non-Goals

Reduce amplification while preserving progressive discovery and identical authoritative results. No persistent reverse index, migrations, production tuning, stale authorization cache or HTTP error reclassification.

## Decisions

- Keep 50 initial results. Request up to 1000 on unfiltered continuations within existing byte limits. Advance by received count, not requested limit. Retain partial progress and stale-generation guards. Keep free text and kind semantics unchanged.
- Use a lighter browse projection on both stores where validation and ranking remain equivalent. Retain the full path otherwise; applying SQL limits before winner selection can change results.
- Deduplicate registry resource digests and batch by at most 500. Preserve the manifest's own collection check and every matching owner, including shared digests. Never fan out concurrent per-item queries.
- Exclude known empty prerequisite arrays before transfer. Keep unknown rows distinct and batch candidate visibility without bypassing root, registry, scope or availability rules. Reuse resolution within a request only.
- Measure store operation time and outcomes including authority, pool states and cumulative wait, failure causes and work sizes. Use finite labels and histograms, not item identities. Compare pool observations under fixed concurrency before recommending tuning.

## Risks / Trade-offs

Larger pages can exceed response budgets; bound them and test overflow without losing accepted rows. Compare base and candidate SQL counts, transferred candidates, timing and allocations on identical 50/500/2000 fixtures. A skip is not PostgreSQL evidence. Use deterministic work assertions rather than timing thresholds.
