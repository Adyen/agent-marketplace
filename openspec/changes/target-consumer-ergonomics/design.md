# Design: Consumer ergonomics for adapters

## Context

Herdr App place delivery trials required manual digest transcription, raw HTTP headers for search, and a coding-agent harness even when the user only wanted to sync an adapter.

## Decisions

- **Search:** Send `X-Agent-Marketplace-Features: adapter-place-v1` from the CLI without changing the server's feature token.
- **Install:** Resolve the exact adapter and resource and apply user-scope, availability, and organization policy checks. Reuse the existing trust prompt and exact root and host binding. Refuse without writes when new trust is declined or unavailable, then use the normal lock, enable, and sync paths after admission.
- **Installation selection:** Use recorded ownership to detect zero, one, or multiple installations in the current state root. Refuse ambiguity with candidate IDs; explicit IDs still require all existing checks.
- **Adapter-only sync:** An enabled adapter removes the requirement for a coding-agent harness, not the requirement for trusted placement.
