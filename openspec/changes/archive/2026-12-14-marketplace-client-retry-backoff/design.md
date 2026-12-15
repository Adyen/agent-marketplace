## Context

`internal/marketplace/Client` performs all Marketplace API HTTP calls through two internal `GET` helpers: `getJSONMode` and `getRawResponseLimit`. Both call `c.do(req)` once using `defaultTimeout = 30 * time.Second` on `http.DefaultTransport` (which uses a 30-second dial timeout).

## Decisions

- **Bounded attempt budget:** Up to 3 attempts total (1 initial + 2 retries) for read-only `GET` requests. Default per-attempt timeout is `10 * time.Second`, with a cloned default `http.Transport` configured with a `5 * time.Second` dial timeout and `5 * time.Second` TLS handshake timeout. Worst-case duration against a blackholed host stays around ~31 seconds rather than multiplying to 90 seconds.
- **Explicit caller overrides:** `WithTimeout(d)` sets the per-attempt timeout on the client's default `http.Client`. `WithHTTPClient(hc)` uses the caller-supplied `*http.Client` as-is per attempt while still enforcing same-origin redirect checks and caller context cancellation.
- **Retryable vs non-retryable classification:**
  - Retryable transport errors: `net.Error` timeouts, `context.DeadlineExceeded` caused by the per-attempt timeout while `ctx.Err() == nil`, `io.EOF` / `io.ErrUnexpectedEOF`, connection reset / broken pipe, and other transient dial/transport failures that are not redirect-policy refusals.
  - Retryable HTTP statuses: `429`, `502`, `503`, `504`. Response bodies are drained (bounded) and closed before retrying. If a valid `Retry-After` header (delta-seconds or HTTP-date) is present, the delay uses it capped at the max backoff (`2 * time.Second`) and bounded by the caller context.
  - Non-retryable: caller `ctx.Err() != nil`, HTTP `400`/`401`/`403`/`404`/`410`/`422`/`500`, `validateRedirectTarget` errors, oversized response bodies, and JSON decode / validation errors.
- **Backoff & testability:** Base backoff `250 * time.Millisecond` doubling per retry (`250 ms`, `500 ms`) with +/-25% jitter, capped at `2 * time.Second`. Backoff wait selects on `ctx.Done()` so cancellation returns immediately. Inject an internal sleep/jitter hook on `Client` so unit tests verify attempt counts, backoff progression, `Retry-After` capping, and context cancellation deterministically without wall-clock sleeps.
- **Logging:** Log each retry attempt at debug/warn level with `req.URL.Redacted()`, attempt index, delay, and error/status; never log credentials or unredacted URLs.

## Risks / Trade-offs

- **Slightly shorter single-attempt ceiling (10 s vs 30 s):** Slow but eventually succeeding single responses >10 s would time out and retry. Production Marketplace API p99 is <1 s across all routes (and ~5 ms for well-known), and callers needing a custom timeout can still pass `WithTimeout(d)` or `WithHTTPClient(hc)`.
