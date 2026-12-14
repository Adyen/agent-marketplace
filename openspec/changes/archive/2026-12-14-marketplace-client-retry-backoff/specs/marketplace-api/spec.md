## ADDED Requirements

### Requirement: Bounded retry and backoff for Marketplace HTTP GET requests

The Marketplace HTTP client SHALL retry transient transport errors and HTTP `429`, `502`, `503`, or `504` responses on read-only `GET` requests up to 3 total attempts with jittered exponential backoff (250 ms base, 2 s cap), using a 10-second default per-attempt timeout with 5-second dial and TLS handshake timeouts while honoring caller `WithTimeout`, `WithHTTPClient`, and context cancellation.

#### Scenario: Transient transport timeout recovers on retry
- **WHEN** a Marketplace `GET` request (such as `/.well-known/agent-marketplace.json` or an artifact download) fails on the first attempt with a per-attempt timeout or connection reset while the caller context is still active
- **THEN** the client waits a bounded jittered backoff delay and retries the request on a fresh attempt
- **AND** returns the `200 OK` response when a subsequent attempt within the 3-attempt bound succeeds

#### Scenario: Transient gateway and rate-limit statuses retry and cap Retry-After
- **WHEN** a Marketplace `GET` request receives HTTP `429`, `502`, `503`, or `504`
- **THEN** the client drains and closes the failed response body, waits a bounded backoff delay (honoring a valid `Retry-After` header up to the 2-second cap), and retries up to 3 total attempts
- **AND** returns the final `APIError` if all 3 attempts fail

#### Scenario: Caller context cancellation or deadline stops retries immediately
- **WHEN** the caller context is canceled or its deadline expires during a failed attempt or while waiting in backoff
- **THEN** the client stops immediately without sleeping or starting another attempt
- **AND** returns the wrapped context error

#### Scenario: Non-retryable HTTP status and policy errors do not retry
- **WHEN** a Marketplace `GET` request receives HTTP `400`, `401`, `403`, `404`, `410`, `422`, or `500`, or fails same-origin redirect validation or response decode/size validation
- **THEN** the client returns the error after the single attempt without retrying
