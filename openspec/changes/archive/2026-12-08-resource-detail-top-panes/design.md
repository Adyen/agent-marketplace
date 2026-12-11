# Design

## Layout

- Wrap the resource detail header (`<header>`) and installation controls (`installation-panel`) in a shared hairline-bordered frame (`.marketplace-record__panes`).
- Split the primary row into a `1.35fr / 1fr` grid on wide viewports (`>= 1024px`), constraining description text to `68ch` while keeping the install command immediately adjacent.
- Render `Requires` and `Required by` in a 50/50 split row (`>= 768px`) directly under the primary row when `resource.requires !== undefined`, stacking cleanly on narrower viewports.
- Bound each relationship list (`max-height: 12rem; overflow-y: auto`) so long lists remain navigable without pushing the Content tab below the fold at desktop viewport height.
- Differentiate `resolved`, `external`, and `unresolved` badges using existing Marketplace semantic color tokens in both light and dark themes.
