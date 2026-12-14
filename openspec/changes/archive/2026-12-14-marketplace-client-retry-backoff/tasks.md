## 1. Marketplace HTTP Client Retry and Transport Timeouts

- [x] 1.1 Update `internal/marketplace/client.go` default client/transport to use a 10s default per-attempt timeout and a cloned default transport with 5s dial and 5s TLS handshake timeouts, preserving `WithTimeout` and `WithHTTPClient` overrides.
- [x] 1.2 Implement bounded retry (max 3 attempts total) with context-aware jittered exponential backoff (250ms base, 2s cap, `Retry-After` honored up to cap) and redacted retry logging across both `getJSONMode` and `getRawResponseLimit`.
- [x] 1.3 Classify retryable transport errors and HTTP statuses (`429`, `502`, `503`, `504`) vs non-retryable failures (caller context cancellation/deadline, `400`/`401`/`403`/`404`/`410`/`422`/`500`, redirect-origin refusals, body-limit and decode errors), ensuring failed response bodies are drained and closed before retry.

## 2. Tests and Spec Traceability

- [x] 2.1 Add deterministic unit tests in `internal/marketplace/client_test.go` (using an injected sleep/jitter hook, no real sleeps) bound with `// spec: marketplace-api/<scenario-slug>` annotations covering all four scenarios for both JSON and raw `GET` paths.
- [x] 2.2 Run `make test TEST_PACKAGES=./internal/marketplace TEST_FLAGS="-count=1"`, `make spec-check`, and `make validate`.
