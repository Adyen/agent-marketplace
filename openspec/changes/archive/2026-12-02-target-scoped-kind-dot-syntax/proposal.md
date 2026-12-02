# Change: Replace `%2F` with dot syntax (`<target-id>.<local-kind>`) in human-facing locators and CLI arguments

## Why

Target-profile scoped kinds currently require URL-encoded `%2F` in human-facing configuration locators (`tools/herdr-app%2Fmod/night-light`) and CLI arguments (`target verify 'herdr-app%2Fmod/night-light'`). Requiring percent-encoding in YAML and CLI commands leaks HTTP transport encoding into user-facing syntax.

## What Changes

- Replace `%2F` in human-facing locators, consumer v4 configuration selectors, CLI commands (`target verify`, `status`, `list`, etc.), and human-readable output with `<target-id>.<local-kind>` (for example `tools/herdr-app.mod/night-light` and `herdr-app.mod/night-light`).
- Keep URL percent-encoding strictly inside the HTTP transport layer for Marketplace API routes.
- Reject malformed scoped kind tokens with clear diagnostics naming the `<target-id>.<local-kind>` format.

## Capabilities

### Modified Capabilities

- `target-profile-place`: Use `<target-id>.<local-kind>` instead of `%2F` in human-facing locators and CLI arguments while keeping HTTP transport encoding internal.

## Impact

- `pkg/marketplace/nameutil/`, `internal/config/`, `cmd/agent-marketplace/target.go`, `internal/pipeline/`
- `site/docs/how-to/approve-and-deploy-a-place-target.md`, `site/docs/reference/cli.md`, `site/docs/reference/marketplace-resource-locators.md`

## Release note

Breaking: Place package locators in v4 configuration and CLI arguments now use `<target-id>.<local-kind>`. Replace `%2F` with `.` in the kind segment of those locators; Marketplace HTTP URLs are unchanged.
