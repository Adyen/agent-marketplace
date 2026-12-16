# Design

## Context

V4 source groups retain ordered include and exclude decisions, while legacy resource selectors cannot represent exact scoped Place package exclusions. Direct Place package resolution currently bypasses the normal resolver exclusion predicate. TUI collision inspection also batches direct packages across approved targets and models every package file as an independent whole-file destination.

## Goals / Non-Goals

**Goals:**

- Apply only the existing source-bound v4 exclusion authority to direct Place requests.
- Keep direct Place delivery restricted to package kinds the direct path can place.
- Preserve independent TUI collision evidence when one target's direct package is unavailable.
- Treat aggregate fragments as claims to entries rather than whole-file destinations.

**Non-Goals:**

- Add scoped wildcard syntax or new cross-layer exclusion authority.
- Change required selections, explicit profile selection, ambiguity handling, ownership, pruning, register execution, lock formats, or hosted Marketplace behavior.
- Change status read lifetime, caching, or ordinary hosted resolver failure policy.

## Decisions

- Keep exact scoped exclusions in the ordered v4 decisions instead of coercing them into legacy per-kind selectors. Reuse the resolver's existing source precedence and canonical registry identity checks for direct Place requests; only source-wide `*` and exact package locators suppress them.
- Skip excluded requests before opening their source. Continue resolving the selected profile and target admission so an already-approved target can be inspected and owned output can follow existing fenced pruning rules.
- After a direct package loads, reject a non-empty registration ID with a stable diagnostic before package requirements, host execution, or publication. Hosted Marketplace register packages keep their current delivery path.
- Resolve direct package candidates separately for each approved target. A direct inspection error warns and skips only that target; hosted candidates remain resolved as one batch. The collision projection skips aggregate fragments and packages with no regular files because they do not claim whole-file paths.
- Keep the TUI journey on the existing fixture and introduce the new authored selections only after its original settled baseline. This keeps current collision remediation as a control and tests the partial-results and aggregate cases through real key input.

## Risks / Trade-offs

- Exclusion decisions depend on the runtime config adapter retaining source metadata and ordered decisions. Regression coverage must include authored v4 input and both directory and Git source identity.
- TUI collision inspection reports whole-file collisions only; entry-level aggregate conflicts remain owned by the existing planner and are not expanded into new TUI diagnostics.
