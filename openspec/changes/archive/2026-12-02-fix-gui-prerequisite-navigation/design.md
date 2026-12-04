## Decisions

Use the existing inspector dismissal path for a successful jump only when it is an open overlay. After the display updates, focus and scroll the selected Resource row as usual. Keep the docked inspector open and leave navigation without a target unchanged.

The Requires and Required by sections already render independently. Correct the specification and test the dependent-only case rather than changing rendering.
