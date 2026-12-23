# Design: Replace `%2F` with dot syntax (`<target-id>.<local-kind>`) in human-facing locators and CLI arguments

## Context

`target_id` and `local-kind` both use `[a-z][a-z0-9-]*`, so neither can contain `.` or `/`. Using `.` to join them into `<target-id>.<local-kind>` (for example `herdr-app.mod`) is unambiguous against `/` path separators in locators, `:` separators in `metadata.requires` (`herdr-app.mod:night-light`), and built-in unscoped resource kinds (`skill`, `command`, `subagent`, `hook`, `mcp`, `plugin`, `collection`, `target-profile`).

## Decisions

- **Human-facing syntax:** Use `<target-id>.<local-kind>` everywhere users author or read scoped kinds: v4 `config.yaml` locators (`tools/herdr-app.mod/night-light`), CLI arguments (`target verify herdr-app.mod/night-light`), and status/list output.
- **Internal wire encoding:** Keep any percent-encoding strictly inside the HTTP client/server route layer so users never type or see `%2F`.
- **Strict validation:** Reject invalid or legacy `%2F` tokens in human-facing inputs with a clear diagnostic pointing to `<target-id>.<local-kind>`.
