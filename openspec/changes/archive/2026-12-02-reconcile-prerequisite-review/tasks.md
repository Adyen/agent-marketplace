## 1. Restore release-N compatibility

- [x] 1.1 Keep advisory retention separate from writes and stale-output pruning, using the marker merge's verified input.
- [x] 1.2 Preserve prerequisite selection and removal boundaries and validate Marketplace detail relationships.

## 2. Preserve complete prerequisite feedback

- [x] 2.1 Queue TUI overflow without exceeding the notification limit; exercise the actual toggle and persisted selection in a terminal journey.
- [x] 2.2 Page long Marketplace relationship lists without rejecting or truncating valid responses; cover full counts, order, and reachable links.

## 3. Verify

- [x] 3.1 Run focused regressions and the build, E2E, TUI, and web gates; reconcile published documentation. The spec gate runs on the archived candidate.
