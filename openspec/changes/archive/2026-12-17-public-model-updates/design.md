## Context

The audit combines documentation fingerprints with inventory comparison. A nonzero status triggers publication, so routine drift resembles an outage. A permanent branch can outlive its review.

## Goals / Non-Goals

Keep independent sources useful during outages. Do not provision vendor credentials, infer IDs, retire models, refresh baselines or merge automatically.

## Decisions

- Review each harness's public sources and reuse deterministic adapters. Separate inventory observations from documentation fingerprints even when a page supplies both. Preserve offline Cursor parsing without scheduling a login-dependent command.
- Route proposals from a valid report, not a failed job. Keep source warnings and summaries. Invalid reports and broken tooling are not partial coverage.
- Isolate public collection from GitHub writes. Give only the monitor issue-write access and only the publisher branch and PR access. Treat upstream values as data, not shell input.
- Find the open automation review, verify ownership and guard against head changes during publication. Use a unique new branch when no open review exists. Validate before pushing and restrict publication to catalog files.

## Risks / Trade-offs

Public coverage can lag account-specific listings. Unknown is preferable to a fabricated mapping. Exercise outages and branch races with offline fixtures and simulated GitHub operations, not live writes.
