# Resource detail top split panes and prerequisite visibility

## Why

On resource detail pages with long documentation, `Requires` and `Required by` were buried at the bottom of the Content tab. Readers had to scroll past the entire primary file to see dependencies, and the top header stretched across the full page width in a single stacked column.

## What

- Split the top section of the resource detail page into hairline-separated panes: identity and provenance beside installation controls, with `Requires` and `Required by` in a paired row directly beneath when prerequisite data is present.
- Show item counts and distinct visual badge states (`resolved`, `external`, `unresolved`) with bounded scrolling for long lists so the Content tab remains visible above the fold and relationships stay visible across tab switches.

## Release note

Resource detail pages now group identity, installation, and prerequisite relationships (`Requires` and `Required by`) into split panes at the top of the page above the tabs, keeping dependencies visible without scrolling past resource content.
