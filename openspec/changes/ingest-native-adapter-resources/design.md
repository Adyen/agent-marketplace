# Design

## Context

Harness discovery reads source layouts. Direct adapter resolution and hosted assessment instead open exact curated packages. Local resource import already validates explicit mappings. Extend that model: an adapter can supply repeatable source declarations instead of requiring a curator to write each mapping.

## Goals / Non-Goals

Use one read-only interpretation for both paths. Keep curated input valid, repository files byte-exact and destination permissions independent of discovery. Do not add a harness, arbitrary scripts, a second package format, an upstream rewrite, a background repacker or a new UI.

## Decisions

1. Explicit `source_adapter` selects an adapter ID on the source or registry root. Reuse exact built-in or configured profile resolution, never ambient detection of arbitrary adapters. Bind rules to the full adapter digest. Keep legacy documents valid and unknown fields strict. Document reader compatibility before emitting new declarations; no automatic configuration migration.
2. Use optional `kinds.<kind>.ingest` data. Define a small strict grammar for anchored relative path segments, marker matches, stable names, bounded file/tree selection, metadata, declared helper links and aggregate fragments. No shell, network, code parsing to infer dependencies, or general expression language. An adapter without these rules still supports curated packages. Test a synthetic second adapter so the worker cannot depend on Herdr-specific branches.
3. Resolve the selected root from the exact source, including required checkout paths. A standalone name must not depend on a random checkout directory. Use existing filesystem boundaries and import validation to construct a package in memory. Make discovery order deterministic. Preserve original relative paths, revision and assessment evidence, not fictitious curated paths. Treat collisions as errors, not first-match precedence. Do not separately discover embedded skills in an adapter-only root.
4. For Herdr, cover `plugins/<owner>/<plugin>/mods/<name>/mod.json`, `mods/<name>/mod.json` and standalone `mod.json`. Scope companion metadata and key fragments to their owners. Use explicit data for helpers that the native metadata cannot identify; never assume every sibling is required. Validate against the existing permitted destinations, including exact declared support files. Missing authority or ambiguous ownership is a diagnostic, not permission to rewrite source bytes, widen paths or silently drop files.
5. Both direct and mirrored sources retain existing acquisition, analysis, dependency, approval, sync, ownership and retirement semantics. Changes in source selection or adapter rules must invalidate stale discovery. No reuse of a trust decision for a different adapter digest. A failed refresh preserves the last good publication.

## Risks / Trade-offs

Marker collisions and missing support files are more visible than in a manually curated copy. Report the source and reason. Discovery, successful package validation, initial host loading and runtime readiness are distinct claims. Verify against a private snapshot locally without publishing its files or identifiers; use synthetic fixtures for public tests. If any real mod cannot validate within scope, record the gap and stop before claiming compatibility.
