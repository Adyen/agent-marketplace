# Design

## Context

The hosted API enumerates six kinds. Explicit Git and directory sources already interpret Factory catalogs. A result that only links to Git would force manual setup and bypass hosted revision policy.

## Goals / Non-Goals

Make an existing Factory catalog searchable and installable as packages. Do not change native delivery, migrate local installations, require repository restructuring or introduce other catalog formats.

## Decisions

- Reuse Factory parsing within hosted refresh. Resolve catalog-relative paths against the catalog directory within authorized registry content. Do not expand trust through catalog entries. Keep loose discovery outside package boundaries intact.
- Append `plugin` to the shared wire vocabulary and regenerate clients. Use existing revision and artifact mechanisms to bind manifest, members and supporting bytes. Never reconstruct a pinned inventory from the latest branch. Preserve existing identities for unrelated kinds.
- Drive search filters from advertised capabilities. Reuse the resource page and its security controls. Show a member inventory, not standalone install links. Route verified packages through the existing plugin delivery policy rather than duplicating target logic or treating plugins as collections.

## Risks / Trade-offs

Older clients may not understand a new kind. Exercise mixed catalogs and older capabilities, document compatible clients and gate rollout on passing interoperability checks. Isolate authoring errors without swallowing infrastructure failures. Test policy refusal and file ownership with pre-existing output. Deployment and registry refresh are necessary before live results appear.
