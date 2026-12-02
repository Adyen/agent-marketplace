# Windows source contributions

Windows is a source contribution target, not a supported release platform. The
check below covers only its declared witnesses; it does not promise a working
whole-tree build, production-ready executable, or CLI parity. Official Windows
CLI and desktop GUI binaries, installers, packages, previews and downloadable
CI binaries are unavailable. macOS and Linux remain the release platforms.
Contributors may build ported code locally for personal testing; those builds
are not official releases or assurances of production readiness.

## Run the native slice

From a clean checkout on native x64 Windows, install Git, PowerShell 7 and the Go
version selected by `go.mod`. Ordinary public modules require network access or
a populated Go module cache. No installed Agent Marketplace CLI, Make, Bash,
WSL or private services are needed. At the repository root:

```powershell
pwsh -NoProfile -File ./scripts/test-windows.ps1
```

The script forces Windows amd64 with CGO disabled and runs the packages and
top-level witnesses declared in `tools/witness-check/windows_contribution.go`.
The initial slice is `github.com/Adyen/agent-marketplace/pkg/harness-compilation/jsonc`:

- `TestJSONReadersRetainAcceptedDepthAndNativeBytes`
- `TestJSONReadersRetainNestedDiagnosticPaths`

These witnesses cover shared-configuration JSON parsing, byte preservation and
diagnostic paths, not filesystem materialization or the CLI. Hosted native
execution of this initial slice is **pending**; a local cross-build is not
native evidence. The command logs the Go runtime, platform, each package and
witness, package/test output and errors. A missing, skipped, failed or
unfinished required run, failed build, or nonzero test process fails the check.
Investigate the logged package, witness and producer diagnostics; do not bypass
or remove a failing witness to obtain a green result.

## Extend coverage

For each claimed behavior, identify the applicable contract and add its package
and required top-level native witness to the declaration. Retain existing
witnesses, including positive controls. A parent passing with a skipped required
child is not sufficient. A privilege-dependent test is supplemental unless
another non-skipping native witness proves the same mandatory behavior. Update
the coverage record, applicable OpenSpec delta, and tests; supply the hosted
Windows run and relevant Unix regression evidence in the contribution.

For the separate filesystem follow-up #1125, extend the gate with native NTFS
evidence for junction and hard-linked output refusal, cleanup of only
attempt-created empty directories, outside-byte preservation, a legitimate
in-scope success, and other claimed behavior such as special filenames. A
symlink-creation skip does not prove junction refusal. Run relevant Unix
regressions; this foundation does not import or require that port.

## Parity evidence and release decision

This record is a starting inventory, not an exhaustive capability list. Every
row and architecture below remains **unproven**, including the proposed
baseline until actual hosted native evidence is recorded. For release review,
enumerate every applicable supported capability at the candidate revision
against specs, commands/flags, harness targets and Unix gates. For each record
the contract, Unix control, required Windows witness, OS, architecture,
toolchain, immutable commit SHA and hosted run, result and open gaps. Refresh
evidence whenever the behavior or candidate changes; missing, stale, skipped,
unexecuted or failed evidence is an open gap.

| Area | Current status and evidence needed |
| --- | --- |
| JSON configuration parsing | Baseline witnesses declared; native hosted run pending. |
| Public CLI and config | Unproven: command/flag success and refusals, v4 roots, includes, precedence, exit status, diagnostics and no unintended writes. |
| Acquisition and transactions | Unproven: directory, Git and Marketplace acquisition, exact snapshots and locks, offline use, updates, rollback, crash recovery and shared-state interoperability. |
| Filesystem and materialization | Unproven: containment, identity, links/reparse points, aliases, permissions/ACLs, atomic publication, no-op preservation, backup, safe prune and materialization modes. |
| Harness targets and resources | Unproven: every target, source layout, resource kind and scope; install, sync, drift, remove, conversion, plugin delivery and preservation of handwritten and owned entries. |
| User interaction | Unproven: native real-terminal TUI journeys and redirected/non-interactive operation. |
| Service and processes | Unproven: `serve`, shipped entry points, APIs, authentication, lifecycle, cancellation and subprocesses. |
| Candidate packaging | Unproven: clean-machine execution of the exact staged candidate for every intended architecture, installation, discovery, update, checksums and end-to-end workflows. Use private transient staging. |
| Architectures and GUI | Windows x64 hosted evidence pending; all other Windows architectures unproven. CLI parity never approves the GUI, which needs its own full parity and release decision. |

Equivalent OS mechanisms may satisfy the same observable contract, but weaker
safety, missing workflows or a reduced support matrix do not. A green subset or
installation smoke test is not parity. No percentage or override promotes the
platform. After all applicable evidence has zero open gaps, a separate reviewed
OpenSpec release-enablement change and explicit maintainer sign-off are still
required. Until then the exact approved release asset set excludes Windows.

## CI rollout and recovery

`Windows contribution check` runs on pull requests admitted by GitHub, merge
groups and main pushes using a hosted native Windows x64 runner. Forks remain
subject to GitHub's normal approval policy; no secrets or binary artifacts are
needed. Once real PR and merge-group runs show the status exists, a maintainer
must make it required in the main ruleset and verify a failing run blocks merge.
Workflow YAML alone does not enable branch protection.

Record the candidate SHA, hosted check URL, native toolchain and results alongside
the Unix controls and gaps. On an outage or regression the status remains
unsatisfied: repair or revert the faulty change through review, rather than
allowing failure, shrinking coverage or relaxing the release block.
