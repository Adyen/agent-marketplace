# Change: Bounded retry and backoff for Marketplace HTTP client

## Why

Read-only Marketplace `GET` requests in `internal/marketplace/client.go` currently execute once with a 30-second `http.Client.Timeout` and no retry logic. When a user's machine hits a brief network disruption (VPN reconnect, laptop wake from sleep, Wi-Fi switch, or dropped TCP SYN) or a transient gateway status (`429`, `502`, `503`, `504`), the single attempt hangs or fails immediately. Because organizations without a deployed acquisition lock acquire transient organization Marketplace locks on every online command and TUI startup, even short network blips surface as user-facing startup and sync failures.

## What Changes

- Add bounded retry with jittered exponential backoff to read-only `GET` requests in `internal/marketplace/client.go` (`getJSONMode` and `getRawResponseLimit`).
- Split the default client timeout to 10 seconds per attempt (with 5-second default dial and TLS handshake timeouts on a cloned default transport) and up to 3 total attempts (1 initial attempt plus 2 retries) with ~250 ms and ~500 ms jittered backoff (~31 s worst-case total).
- Retry only transient transport errors (per-attempt timeout, connection reset, unexpected EOF, temporary network errors) and transient HTTP statuses (`429`, `502`, `503`, `504`), honoring `Retry-After` up to the backoff cap while draining and closing failed response bodies.
- Stop immediately without sleeping or retrying when the caller context is canceled or its deadline expires, or on non-retryable responses (`400`, `401`, `403`, `404`, `410`, `422`, `500`), redirect-origin refusals, body-limit rejections, or JSON/schema decode failures.
- Preserve custom `WithTimeout(d)` and `WithHTTPClient(hc)` behavior per attempt and emit redacted retry diagnostics via `slog`.

## Impact

- Affected specs: `marketplace-api`
- Affected code: `internal/marketplace/client.go`, `internal/marketplace/client_test.go`
- Non-goals: TUI error categorization/recovery copy (`NG1`), Git registry retries or server-side handlers (`NG2`), organization lockfile semantics or offline collection fallback (`NG3`), new user-facing config keys or CLI flags (`NG4`).

## Release note

Marketplace reads now retry up to twice after brief network failures, rate limits, or temporary gateway errors. Each attempt has a default timeout of 10 seconds.
