## Context

Devin's authenticated CLI lists account-specific variants. Public proxy listings aggregate them and can advertise more levels than the CLI.

## Goals / Non-Goals

Surface missed families without treating an aggregate ID or a benchmark as a native selector. Do not change the credential or publication boundaries.

## Decisions

Compare public CLIProxyAPI family IDs with existing Devin spellings, normalizing punctuation only for duplicate suppression. Check exact blog paths in Cognition's sitemap and look for explicit CLI availability in release text. Keep findings separate from inventories and never generate YAML from them.

Produce a title and model table from the same planned additions. Reuse the existing offline conversion gate before pushing, without granting workflow-dispatch privileges.

## Risks / Trade-offs

Conservative announcement matching can miss releases. Mark unmatched leads as third-party only. Bound requests and keep independent inventories usable on outages.
