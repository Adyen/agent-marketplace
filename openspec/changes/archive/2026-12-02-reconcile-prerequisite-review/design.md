## Context

Release N defaults to advisory prerequisite resolution and adds only read support for Marketplace prerequisite pins. This review restores the existing guarantees rather than changing the rollout.

## Goals / Non-Goals

Keep prerequisite feedback complete, preserve valid Marketplace detail responses, and retain admitted output without changing selection, ownership, or publication policy. Do not add a TUI dialog, API pagination, new acquisition-lock writes, or a new configuration setting.

## Decisions

- Apply marker preview retention to the same verified merge input the SDK uses for comparison and publication. Do not reuse values from an earlier snapshot. Protect verified existing backing paths from shared compiled-cache pruning separately from the desired write set.
- Qualified Git and directory removal of a still-required optional resource uses the existing exclusion operation when expansion is enabled. It leaves the requiring resource and any collection selected. The ordinary two-step collection path remains unchanged for resources not covered by that rule.
- Queue prerequisite notices that do not fit in the visible notification strip and show them as earlier notices expire. Other notifications keep their existing behavior.
- Validate every returned relationship entry. Render each section in independently navigable pages with a visible range; keep full counts and declaration order, including repeated prerequisites.

## Risks / Trade-offs

Later prerequisite notices take longer to appear when the strip is full. Web paging limits rendered rows, not response size or validation work.
