# Design: Human-friendly default output and `--json` flag for target commands

## Context

Terminal users running `agent-marketplace target dry-run` receive a single unindented line of JSON, while `target approve` uses human-readable output by default and supports `--json`.

## Decisions

- **Human-readable default:** Print a clear, aligned text summary showing status (`VALID` or `REFUSED`), profile ID and revision, package identity, mappings/fragments, excluded files with reasons, advisory requirements and manual setup, destination check (claims and conflicts), and diagnostics.
- **Indented `--json` flag:** Passing `--json` emits 2-space indented JSON using the existing `schema_version: 1` schema without changing field names, types, or refusal codes.
- **Refusal exit codes unchanged:** Both text and `--json` modes exit nonzero on refusal and print diagnostics.
