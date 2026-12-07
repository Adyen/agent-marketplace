## MODIFIED Requirements

### Requirement: Place package wire identity

Scoped resource kind values SHALL use `<adapter-id>/<local-kind>` in structured
data, and adapter definitions SHALL use the virtual kind `adapter`. Adapter-aware
requests SHALL opt in with `X-Agent-Marketplace-Features: adapter-place-v1`. In
a Marketplace API or browser route the kind-internal slash SHALL be the single
literal escape `%2F`; split the escaped route before decoding and decode that
token once. Other tokens and existing kind routes retain their existing syntax.
An invalid, noncanonical, extra or ambiguous escape in the scoped kind MUST
refuse before lookup.

#### Scenario: Scoped package routes use a single kind escape

- **WHEN** an adapter-aware client requests a declared scoped kind using its
  canonical escaped route with `adapter-place-v1`
- **THEN** the API MUST resolve the exact structured kind
- **AND** lowercase, double-escaped and raw slash alternatives MUST refuse,
  without changing matching for existing routes
