# Design

## Context

See proposal.md for motivation and `specs/marketplace-resource-moderation/spec.md` for the behavior contract. The admin registry page currently has placeholder Resources and Findings views, and the admin API requires adopted database configuration. In `pkg/marketplace/api/availability.go`, the server computes current availability from the resource assessment, licensing, withdrawal, and revocation; rejected assessments can currently become operator-exposed. `internal/pipeline/install_marketplace.go` prepares direct and collection installs and applies risk consent to the preview findings before commit.

## Goals / Non-Goals

**Goals:**
- Give authorized administrators an evidence-aware review and action path for one source resource.
- Make the Marketplace's current moderation state authoritative for newly prepared direct and collection installations in both acquisition modes.
- Preserve immutable Resource assessments and their findings while preventing moderation from weakening unrelated controls.

**Non-Goals:**
- Change analyzers, findings, or their policy outcomes.
- Turn an acceptance into a clean scan, blanket warning suppression, or a change to global or registry-wide policy.
- Remove an existing Marketplace installation, recall bytes already acquired, or make a new online decision enforceable while a client is offline.

## Decisions

### Stable, source-scoped moderation identity

Key moderation by stable Marketplace instance ID and Resource coordinate: Registry ID, kind, and registry-local name. Do not key it by registry slug, origin URL, commit, installed name, or content digest alone. A rejection therefore follows that coordinate across newer revisions, while same-named resources in another registry and siblings in the same registry remain independent. Keep moderation separate from the immutable Resource assessment and the global/registry `rejected_resources` policy.

### Bind acceptance to content and semantic evidence

Store an acceptance against the current resource content digest and a deterministic projection of the current security evidence. The projection includes the semantic finding identity and values needed to distinguish findings, including analyzer/report identity and coverage where applicable, but excludes assessment timestamps, refresh times, registry commits, and other provenance-only fields. An unchanged refresh with the same content and evidence keeps the acceptance; changed content or findings, including findings that change while bytes stay identical, requires review again. Do not rewrite, remove, or normalize the original Resource assessment or its findings.

### Keep moderation distinct from availability policy

Persist moderation state in the Marketplace metadata store as a distinct per-coordinate record, with updates serialized against the current reviewed evidence. An admin action carries the evidence it reviewed; the server compares it with current content and findings in the write transaction and refuses stale or unauthorized actions without changing state. The admin API is only available in the existing adopted database-management mode, so no new file-mode mutation path is introduced.

Apply rejection in the server's authoritative availability path before any operator-exposed assessment result can make the coordinate installable. A risk acceptance affects only the matching resource's security-warning consent decision; it must not turn findings into an allow result or bypass license, revocation, withdrawal, or other policy blocks. Lifting rejection removes only the per-coordinate rejection and re-runs ordinary availability evaluation.

### Enforce against current state for every installation path

Expose the current moderation outcome and evidence needed by the consumer through the versioned API contract and generated clients. Revalidate current Marketplace availability and evidence at install commit, not only from a possibly stale preparation preview; if current authority cannot be obtained, refuse before writes. Check the target resource and each collection member independently; do not infer authority from cached client state or from an accepted collection root. Refuse the complete install before publishing config or lock changes or materializing harness files if any selected member is rejected. Apply the same outcome to mirror and index-only acquisition; the latter still obtains and verifies its content from Git.

### Admin interaction storyboard

The source-resource review row shows the exact resource identity, current findings, and current action status. Its warning state uses this literal control row:

```text
Source: Team tools | skill/review | Security warning | [Accept security risks] [Reject resource]
```

Transitions:

```text
Security warning -- Accept security risks --> Accepted for current content + semantic findings
Accepted -- content or semantic findings change --> Security warning; review is required again
Current status -- Reject resource --> Rejected
Rejected -- Lift rejection --> Normal availability evaluation (not forced allow)
Any status -- stale review, refused action, or API error --> Unchanged status + visible error; no success state
```

## Risks / Trade-offs

- [A finding projection omits a security-relevant field] → Define the projection alongside its API contract and test field-by-field that semantic changes invalidate acceptance while timestamp-only changes do not.
- [A collection check occurs after some consumer state has been published] → Resolve and validate every selected member before the existing config/lock transaction or harness materialization; test refusal leaves all three unchanged.
- [A concurrent refresh changes evidence during an admin action] → Compare the submitted review identity with current evidence atomically and return a conflict without updating moderation state or showing success.
- [An accepted warning is confused with an allow decision] → Keep raw findings and policy outcome visible, and test acceptance together with independent license, revocation, withdrawal, and policy blocks.

## Migration Plan

Add the moderation record through an additive Marketplace metadata-store migration; retain existing assessment and managed configuration records unchanged. Deploy the server/API contract before clients that consume the new moderation response. Existing clients continue to use their current behavior until upgraded. Rollback must preserve the additive moderation data and must not attempt a destructive schema downgrade; any prior server version used for rollback must tolerate the added store state.
