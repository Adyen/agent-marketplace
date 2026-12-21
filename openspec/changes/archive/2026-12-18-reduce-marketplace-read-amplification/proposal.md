# Proposal

## Why

Progressive discovery repeats full searches. Registry manifests fetch owners one digest at a time and resource detail examines unrelated prerequisites. Route latency alone cannot distinguish these costs, pool waits or search cancellations.

## What Changes

Keep the first browse page small, enlarge continuations and reduce search hydration where equivalent. Batch ownership and visibility reads, prune empty prerequisite candidates, and measure work, failures and connection pressure. Compare both SQL backends using fixed fixtures.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `marketplace-catalog-performance`: bounded read diagnostics and equivalent optimized responses.
- `tui-startup`: efficient continuation requests without delaying the first page.

## Impact

Marketplace discovery, public reads, SQL stores, operations metrics, verification and documentation. No schema changes or new public resource fields.

## Release note

Marketplace browsing requests larger follow-up pages while keeping the first results interactive. Operators can distinguish search failures and measure database work and pool waits.
