# Design

## Context

Exact path exclusions do not cover nested test files. Helper checks must still reject missing runtime imports.

## Goals / Non-Goals

Match native development-file conventions without running installers, modifying source or granting new destinations. Do not infer mandatory dependencies or claim runtime readiness.

## Decisions

Keep exact exclusions source-relative. Use a separate basename list with a single optional prefix or suffix wildcard. Prune matches before file counting and helper validation. Reject conflicting declarations at profile load. Reuse existing manual setup metadata and discovered sibling markers for owner-attached packages. A separate same-name directory is not permission to install its contents.

## Risks / Trade-offs

The new built-in digest requires normal reassessment and trust checks. Older strict readers cannot consume the new field; deploy a compatible reader before configuring native sources. The convention intentionally omits test-prefixed names. A runtime dependency on an omitted helper must still fail validation.
