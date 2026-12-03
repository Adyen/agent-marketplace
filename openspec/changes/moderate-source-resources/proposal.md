# Proposal

## Why

Marketplace administrators cannot currently review structured findings or moderation actions for individual source resources, while installation risk acceptance remains a per-install consumer choice. Moderation scoped to one reviewed resource lets operators accept a specific, evidence-bound warning or reject that resource without changing sibling resources or broadening unrelated policy.

## What Changes

- Add an authorized admin review surface for a source resource that identifies its kind, name, current findings, and action status, with actions to accept security risks, reject the resource, or lift a rejection.
- Bind risk acceptance to the reviewed resource content and semantic security evidence so unchanged refreshes retain the review while changed content or findings require review again.
- Make current server-side availability authoritative for direct and collection installs: accepted risks suppress only the matching resource warning; rejection blocks that resource without partial consumer writes and cannot be bypassed by newer revisions or operator exposure.
- Preserve findings and independent license, revocation, withdrawal, and policy blocks; lifting a rejection restores normal availability rather than granting an allow decision. Apply the same review semantics to mirror and index-only acquisition without claiming remote uninstall or offline recall.

## Capabilities

### New Capabilities
- `marketplace-resource-moderation`: Authorized, evidence-bound per-resource security review and server-authoritative installation moderation.

### Modified Capabilities

## Impact

The admin registry page at `web/app/pages/admin/[[...section]].vue`, the Marketplace admin API and persistence, and its OpenAPI/web client contracts need review and mutation support. `pkg/marketplace/api/availability.go` is the current server-side availability decision path; `internal/pipeline/install_marketplace.go` prepares direct and collection installs and currently applies install-time finding consent. The consumer browser journey and API/public/consumer witnesses must prove moderation and unaffected-resource behavior. No scanner or analyzer behavior changes.

## Release note

Marketplace administrators can now accept the reviewed security risks for one resource or block that resource from installation without blocking its source. Acceptance expires when the content or findings change; rejection stays in effect until an administrator lifts it.
