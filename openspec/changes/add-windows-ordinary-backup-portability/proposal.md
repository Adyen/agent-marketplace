# Proposal

## Why

Ordinary backup creation, listing and retention compare file metadata identities with captured handle identities. On Windows those are not comparable, so unchanged backup directories can be rejected as replacements.

## What Changes

- Carry handle-derived identities through ordinary backup source reads, archive creation, listing and retention.
- Use slash-separated archive member names and require native Windows witnesses through the existing contributor gate.
- Keep Codex backup-set parity, restore parity, ACL policy and distribution out of scope.

## Capabilities

### Modified Capabilities

- `backup-recovery`: native Windows ordinary backup creation, listing, retention and directory replacement refusal.

## Release note

none — extends source-only Windows contributor coverage; it does not enable Windows releases.
