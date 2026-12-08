# GUI desktop release notes

## Desktop downloads and in-app updates

Tagged releases, including v5.2.0, do not include desktop app packages. For local builds, use `make gui-package-macos` on macOS or `make gui-package-linux` on Linux. If a newer stable release has no matching desktop package, the app links to the release page instead of offering an in-app update.

Release checks follow the shared `update_check.enabled` setting used by the CLI and TUI. `AGENT_MARKETPLACE_NO_UPDATE_CHECK` and `CI` also turn them off. The earlier `gui.version_check` key was never released and is rejected as an unknown field.

See [Desktop app](../site/docs/install.md#desktop-app) and the [configuration reference](../site/docs/reference/configuration.md).
