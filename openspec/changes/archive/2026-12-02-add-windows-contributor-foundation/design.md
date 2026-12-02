## Context

On main today, `CODING_STANDARDS.md` restricts development to macOS/Linux, `site/docs/install.md` describes downloads for those platforms, and `internal/fsboundary` contains Unix implementations. CI already handles pull requests, merge groups and main pushes. The Makefile produces four CLI release assets (Darwin/Linux, amd64/arm64). The stable release job preserves a copy of the CLI build, assembles GUI assets, verifies the GUI matrix and compares CLI bytes/checksum entries with the preserved copy before uploading `dist/*`. Agreement between two copies does not independently establish that the original set was authorized.

The first filesystem contribution (#1125) is useful precisely because it is narrower than a product port. Do not import its code, LF rules, normative filesystem contract or tests into this foundation. Its authors can rebase on the foundation and reconcile overlapping platform wording rather than maintaining two policies.

## Goals / Non-Goals

- Make a fresh contributor checkout and a hosted native run answer the same question: did every behavior currently claimed for Windows actually pass?
- Never make a release promise from a compile result, a green subset, or a permissive test skip.
- No Windows port, GUI package, install/update channel, unsupported-format compatibility, new consumer configuration, or runtime platform abstraction in this change. No WSL-based substitute. No automatic approval or merge of a follow-up port.

## Decisions

### 1. Start with an always-run, bounded check

Use a stable status named `Windows contribution check`, on a GitHub-hosted Windows x64 runner with native PowerShell, the Go toolchain selected by `go.mod` and `CGO_ENABLED=0`. Run for every PR admitted by GitHub (including forks), merge group and main push, without path filters or planner dependencies that can skip a required check. Prefer this modest cost over a second change classifier while the slice is small. Set a bounded timeout and log runner/toolchain, package, witnesses and failures. Use SHA-pinned actions, read-only repository contents, no persisted checkout credentials, no secrets, no `pull_request_target`, no self-hosted runner and no publishing or reusable binary artifacts. Do not bypass GitHub's approval policy for first-time contributors. Keep Linux/macOS jobs and the release job independent.

### 2. One PowerShell command, explicit package/witness pairs

Proposed contributor command from repository root: `pwsh -NoProfile -File ./scripts/test-windows.ps1`. Prerequisites: native x64 Windows, Git, PowerShell 7, and the Go version in `go.mod`; network or a populated module cache for ordinary public dependencies. No Make, bash, WSL, service credentials or previously installed CLI. Start with `./pkg/harness-compilation/jsonc`, including `TestJSONReadersRetainAcceptedDepthAndNativeBytes` and `TestJSONReadersRetainNestedDiagnosticPaths`: real shared-configuration parsing, byte preservation and diagnostics, not an empty GOOS smoke check. These are candidate baseline witnesses to verify on the hosted runner during implementation; do not claim they already ran there. No requirement to compile `./cmd/agent-marketplace` or all packages at this stage.

Keep one checked-in declaration consumed by the local entry point and CI. Invoke `go test -json -count=1` on each declared package, checking the whole package result and using `tools/witness-check -require` for its named top-level witnesses. Scope the checker per package: its explicit mode uses bare test names. Preserve both producer and checker exit codes (for example, capture the event stream in a temporary file, check the producer and replay to the checker, then clean up). A parent passing over a skipped required child is not evidence: use independently required top-level tests for mandatory cases or explicitly check those child results. Fail on empty declarations, missing events and incomplete execution. CI shows the declared slice; build/test outputs stay temporary. A local cross-build may diagnose compilation but never qualifies as the gate.

### 3. Admit ports incrementally

The port's author identifies the user-visible contract, its package and required native witness; updates the declaration, coverage record and applicable OpenSpec delta; then supplies the hosted run and existing Unix regression evidence. Do not weaken the test to fit the runner. A privilege-dependent test may be supplemental only if a non-skipping witness actually proves the same mandatory behavior; otherwise the claim stays open. Reducing coverage requires an explicit reviewed contract change, not deleting an inconvenient test. Preserve positive controls as well as refusals.

For #1125, require native NTFS evidence for junction refusal, hard-linked output refusal and cleanup of only attempt-created empty directories. Check outside bytes survive and a legitimate in-scope operation succeeds. Include required native evidence for the other behavior the port claims (e.g. special filenames). A symlink-creation skip is not a junction witness. Run relevant Unix regressions too. This describes admission of that follow-up, not filesystem semantics or a hidden prerequisite for the foundation to pass.

### 4. Separate build eligibility from publish eligibility

Continue permitting private, locally built executables and temporary test outputs. Do not publish Windows binaries through Actions artifacts, Releases (including previews), archives, installers or official package feeds. Diagnostic logs may be retained without binaries. Do not add a Windows release target or use a suffix blacklist: a Windows archive need not end in `.exe`. Bind the final upload set and checksum membership to an independently approved, exact asset list (existing four CLI names, existing GUI matrix and checksum file), reject missing/extra files or checksum entries, and retain existing byte-integrity and GUI checks. Validate the final staging directory after all assembly and before any upload; do not use a snapshot of the build output as the policy oracle. No change to released filenames or contents. Future release paths must apply the same rule. Test this offline, not by publishing a trial release.

### 5. Define 1:1 parity as observable outcomes

At release review, enumerate **every** applicable supported capability of the corresponding released binary at the candidate revision, against current specs, command/flag behavior inventory, supported harness targets and Unix gates. The rows below are minimum discovery areas, not an exhaustive allowlist. For each row record reference contract, Unix control, named required native Windows witness, OS/architecture/toolchain and immutable candidate revision/run, result, and gaps. Refresh evidence when behavior or candidate changes. Missing, skipped, unexecuted or failing evidence is an open gap. Equivalent OS mechanisms are acceptable; weaker safety, a missing workflow or a reduced support matrix is not. Platform-specific presentation (such as a native path separator) is not a waiver of behavior. A capability that cannot be proved remains a blocker, not 'not applicable' by convenience.

| Area | Evidence needed before a CLI release |
| --- | --- |
| Public CLI and config | Actual successful and refusal cases across supported commands/flags, v4 roots/includes and precedence; exit status, diagnostics and no unintended writes. |
| Acquisition and transactions | Directory, Git and Marketplace acquisition; exact snapshots, acquisition locks, offline use, update, rollback, crash recovery and interoperability of shared state across platforms. |
| Filesystem and materialization | Containment, identity, links/reparse points, path aliases, permissions/ACLs, atomic publication, no-op preservation, backup and safe prune. Cover supported materialization modes. |
| Harness targets and resources | Every supported target, source layout, resource kind and scope; install, sync, drift, remove, conversion, plugin delivery and preservation of handwritten and owned entries. |
| User interaction | Interactive TUI journeys in a real native terminal, keyboard/input/rendering, refusal/recovery flows, and non-interactive/redirected operation. |
| Service and process behavior | `serve` and other shipped entry points with their observable API, authentication, lifecycle, cancellation and subprocess contracts. |
| Candidate packaging | Native clean-machine run from the exact staged candidate for every intended release architecture; installation, discovery, update, checksums and end-to-end workflows. Use private/transient staging, not a public preview. |

Windows x64 contribution CI is not evidence for another architecture. Specify and justify architecture coverage at release review against the supported product matrix; do not infer it from cross-compilation. The desktop GUI is a different deliverable, never unlocked by CLI parity; any Windows GUI binary requires its own corresponding full parity and explicit release decision. No automatic threshold, percentage complete, or override flag promotes the platform.

## Alternatives and trade-offs

A Linux cross-build is inexpensive but cannot exercise NTFS or a Windows process. A full required Windows suite immediately would block unrelated changes on unported code, while an advisory job can stay red indefinitely. An explicit, growing native slice is intentionally narrower: it costs a hosted job and a maintained declaration, but every green result has a defined meaning. Release authorization remains a separate human-reviewed change with independent evidence, not another interpretation of that green status.

## Rollout and recovery

1. Review this active OpenSpec change first. No policy, workflow, repository setting, asset or runtime behavior changes during proposal review.
2. After approval, implement the runner, witness controls, release boundary, contributor guide and regression tests; prove the baseline on a native hosted run and exercise negative cases. Document the precise supported slice and outstanding gaps.
3. After the status exists on both PR and merge-group runs, a maintainer enables it as required in the main branch ruleset and verifies a failing result prevents merge. Workflow code alone cannot change branch protection. Avoid requiring a nonexistent check.
4. Rebase the first filesystem port; require its own green expanded check before acceptance. Track later packages independently. Do not wait for or publish a product binary.
5. On runner outage or regression, the required status remains unsatisfied; repair or revert the faulty foundation change with review. Never silently turn it into allow-failure, shrink coverage, or relax the release block as recovery. First distribution requires a new OpenSpec change and explicit maintainer approval.
