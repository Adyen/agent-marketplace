## Context

Sorting directories within a root cannot protect an independent resource in a later root.

## Goals / Non-Goals

Preserve independent selections without changing plugin membership or resolving duplicates by content.

## Decisions

Process all ordinary roots before accepted packages. Reuse the first-occurrence check and diagnostics within and across groups. Do not overwrite a resource after building its artifacts.

## Risks / Trade-offs

Colliding package members remain available through their plugin, not a second standalone name.
