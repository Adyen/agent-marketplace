## Why

Prerequisite feedback can lose messages when a toggle generates more than the notification strip can hold. The Marketplace resource page rejects valid detail responses when either relationship list exceeds its rendering limit.

## What Changes

- Show all prerequisite feedback from a toggle without raising the visible notification limit.
- Bound the number of relationship rows rendered at once, without rejecting valid lists or losing entries, links, or the full prerequisite count.
- Restore existing contracts for advisory output retention, source-qualified prerequisite removal, configured lookup, and Marketplace relationship resolution.

## Capabilities

### Modified Capabilities

- `tui-interactions`: Prerequisite toggle feedback continues as notification slots become available.
- `marketplace-web-ui`: Long prerequisite and dependent lists remain complete and reachable.

## Impact

Changes apply to the existing TUI toggle flow and Marketplace resource detail page. They do not change acquisition-lock formats, the expansion default, the Marketplace API, or release-N write policy.

## Release note

The TUI now shows all prerequisite notices from a toggle, even when they do not fit at once. Marketplace resource pages keep long prerequisite and dependent lists navigable. With expansion enabled, removing a still-required optional Git or directory resource with `--from` excludes it on the first removal without deselecting its dependents.
