## Context

Ordinary discovery stops at bundle roots. Simply removing the package exclusion would miss nested packages in mixed roots and expose rejected entries.

## Goals / Non-Goals

Restore independent hosted coordinates. Do not change direct format sources or split package installation.

## Decisions

Read each accepted package as a Factory bundle, not a recursive tree of arbitrary assets. Use ordinary collection discovery and the existing registry-wide resolution, duplicate, analysis and publication rules. Keep the parent scan outside package boundaries.

## Risks / Trade-offs

Registries expose more searchable resources and spend more time scanning. Only recognized resources qualify; package support files do not become standalone coordinates.
