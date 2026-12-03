## Context

The resource list already renders a selected-resource summary, supports mouse navigation and text selection, and saves user view preferences. The layout choice must reuse those paths without changing resource selections or consumer configuration.

## Decisions

- Keep side-by-side as the default and persist `descriptionLayout` alongside existing user TUI preferences.
- Use shared pane geometry for list height, summary position, mouse hit testing, and selectable text regions. Reserve a separator row only when the main area has enough rows.
- Reduce only the stacked summary field list. Preserve descriptions, collection summaries, malformed-resource errors, and the complete full detail view.
- Compute stacked hint placement from rendered field and hint widths. Retain the existing below-fields hint line when two columns cannot fit.
- Preserve the active layout in memory if saving preferences fails, report the existing view-preferences warning, and leave existing preference bytes unchanged.
- Read the latest preferences before saving and replace only the confirmed field, keeping grouping previews and independently saved settings separate.
- Keep the summary's normal height when notifications arrive by taking their rows from the list first. Reserve enough summary rows for narrow identity fields and the fallback hint while retaining a navigable list row.

## Risks and Verification

- Moving the summary can shift selection and mouse regions. Go geometry tests and the preview-selection real-terminal journey cover layout switching and selection continuity.
- Narrow panes can overlap fields and hints. Stacked summary tests cover both column placement and fallback.
- Preference compatibility and failed saves can lose settings. View-preference tests cover old files, invalid values, persistence, and write failure.
- Layout-neutral wording changes existing requirements only to remove assumptions that the summary is always right-hand; their existing scenario bindings remain intact.
