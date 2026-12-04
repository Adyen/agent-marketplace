# Show resource prerequisites in the desktop GUI

## Why

Resources declare prerequisites through `metadata.requires`, and the CLI, TUI, and Marketplace web UI already surface prerequisite relationships and unmet-prerequisite states. The desktop GUI currently omits prerequisite markers on resource rows and does not show declared prerequisites or dependents in the Details inspector, leaving desktop users unable to see why an expansion-selected resource is enabled, which prerequisites are missing, or how related resources connect.

## What Changes

- Expose sanitized, credential-redacted prerequisite metadata on `SnapshotRow` in the desktop GUI local API (`implied`, `hasUnmetPrerequisites`, `requires`, and `requiredBy`, each carrying an optional target `rowId` when a matching row exists in the current snapshot).
- Show inline `Req` and `Unmet req` markers on affected resource rows in the desktop GUI list while leaving preview-only and unrelated rows unchanged.
- Show **Requires** and **Required by** sections in the desktop GUI Details inspector when non-empty, displaying each prerequisite's single status badge (`met`, `implied`, `preview`, `excluded`, or `unmet`), redacted plain-text provider hints, and keyboard-accessible click navigation to any target resource present in the current workspace.

## Non-goals

- Editing `requires.expand` from the desktop GUI Settings window.
- Adding prerequisite confirmation previews or toast notes to Install, Uninstall, Exclude, or Restore actions.
- Fetching uninstalled Marketplace discovery rows' prerequisites over the network.

## Release note

The desktop GUI now marks expansion-selected resources and resources with unmet prerequisites in the resource list, and shows clickable Requires and Required by sections in the Details inspector for resources present in the workspace.
