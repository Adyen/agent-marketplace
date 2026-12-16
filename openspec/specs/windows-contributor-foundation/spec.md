# windows-contributor-foundation Specification

## Purpose
Define how contributors prove incremental changes on native Windows while keeping official binaries unavailable until full parity and independent release approval.

## Requirements

### Requirement: Native Windows contribution check

The project SHALL report a stable Windows contribution status for pull requests, including approved fork runs, merge queue candidates and updates to the main branch. Success MUST mean the declared behaviors executed on native Windows x64 and passed on the candidate revision. The check SHALL NOT require publishing credentials, organization services or a privileged execution context for contributor code.

#### Scenario: A fork contribution gets native feedback

- **WHEN** CI evaluates an approved fork pull request
- **THEN** the contributor sees the Windows check and the outcome of native execution without providing secrets
- **AND** neither cross-compilation nor a test run under WSL substitutes for it

#### Scenario: The merge candidate is checked

- **WHEN** a merge queue candidate or an update to main is evaluated
- **THEN** the same Windows check evaluates that revision with the same required coverage as a pull request

#### Scenario: An incomplete run cannot certify a contribution

- **WHEN** a required behavior fails, skips or does not execute, or the build or test process does not complete successfully
- **THEN** the candidate does not satisfy the Windows check, even if other tests passed
- **AND** missing or cancelled native execution does not count as success

### Requirement: Reproducible incremental scope

Contributors SHALL have a documented native source-validation command and a reviewable declaration of the behaviors it covers. CI and that local command MUST use the same coverage. Newly claimed behavior MUST add native execution evidence in the same contribution without weakening existing Windows, macOS or Linux coverage. Success MUST NOT assert parity for untested capabilities or imply that a full executable is available.

#### Scenario: A contributor reproduces the supported test slice

- **WHEN** a contributor follows the documented steps from a clean Windows source checkout with the stated prerequisites
- **THEN** they can run the declared checks without an installed Agent Marketplace binary, WSL or private services
- **AND** can distinguish what passed from what is not yet covered

#### Scenario: A port extends rather than replaces evidence

- **WHEN** a contribution claims an additional Windows behavior
- **THEN** acceptance requires a native witness for that behavior alongside the existing required witnesses
- **AND** a blanket skip, allow-failure result or a passing build alone cannot establish the claim

#### Scenario: Administration secret resolution runs on native Windows

- **WHEN** native Windows tests resolve an OIDC session secret from an environment variable or a bounded regular file
- **THEN** the expected secret bytes are returned
- **AND** missing or undersized environment secrets and oversized secret files are rejected

### Requirement: Source participation grants no distribution approval

Before demonstrated 1:1 behavioral and safety parity with the released product and a separate maintainer-reviewed release decision, the project MUST NOT distribute an official Windows executable or a package containing it, including as a prerelease or downloadable CI build. Local source builds and transient native test executables SHALL remain permissible. Publication MUST use the explicitly approved asset set rather than infer platforms from the test matrix. A prohibited or unexpected payload MUST stop publication before upload.

#### Scenario: Green native CI does not expand downloads

- **WHEN** a source build or Windows check succeeds while distribution has not been approved
- **THEN** no official Windows binary, installer, preview or binary-bearing CI artifact becomes available
- **AND** existing macOS and Linux release assets remain eligible under their existing gates

#### Scenario: Unapproved payload is refused before upload

- **WHEN** a release staging area or its checksums contain an asset outside the approved release set
- **THEN** publication fails before any assets are uploaded, including when the unexpected Windows payload was present at build time

#### Scenario: Incomplete parity blocks promotion

- **WHEN** a release is proposed with a missing, skipped, failing or stale parity witness, or without a separate reviewed release-enablement decision
- **THEN** the platform remains source-only; neither a green contribution check nor a successful installation smoke test is sufficient
