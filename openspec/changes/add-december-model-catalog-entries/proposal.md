# Proposal

## Why

The December 7 model audit identified documented native model IDs absent from the shipped catalogs. Its proposal job preserved an existing human-edited automation branch.

## What Changes

- Add reviewed Claude Code, Codex, Factory, and Gemini CLI model mappings with destination-specific effort support.
- Keep API-only models and unauthenticated Cursor evidence out of the native catalogs. Leave existing entries, family pins, and audit baselines unchanged.

## Capabilities

### Modified Capabilities

- `harness-model-catalogs`: Add reviewed native model identities and effort encodings.

## Impact

Catalog data and offline conversion fixtures; no resolver or workflow changes.

## Release note

Previously unrecognized documented model IDs now compile to their native harness model names with supported reasoning values.
