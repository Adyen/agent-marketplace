## Why

A contributor can supply a native Windows test report today, but maintainers cannot reproduce that result from a required PR check. The engineering standards actually prohibit Windows-specific changes. Waiting for the entire CLI to work before testing any of it makes small ports hard to accept; calling a few passing packages Windows support would give users the opposite, equally misleading signal.

## What Changes

- Recognize Windows as a **source contribution target**, not a supported release platform. Contributors may compile and test ported code themselves. No promise that the whole tree builds or that a source-built binary is ready for production.
- Establish one required native Windows x64 check with a small, explicit starting scope that works independently of any outstanding port. Each accepted port extends the checked scope in the same change. Keep all existing macOS/Linux acceptance gates.
- Give contributors one PowerShell entry point and maintainers a record of covered behavior, outstanding parity gaps and reproducible evidence. A green job establishes only its declared coverage.
- Keep the official binary distribution closed to Windows across stable, preview and pre-release channels. CI participation never changes the publishing matrix. Require 1:1 parity and a separate, reviewed release-enablement change; neither this proposal nor the first filesystem port authorizes release.

## Capabilities

### New Capabilities
- `windows-contributor-foundation`: contributor-visible native validation, incremental admission, and separation of source testing from official distribution. Distinct from filesystem semantics so a later port can add its own platform requirements independently.

### Modified Capabilities
- None. Existing runtime, harness, installer, GUI and interoperability contracts continue to apply unchanged.

## Impact

Implementation would touch engineering and contributor guidance, the pull request checklist, CI, its local test entry point, and release-payload verification. It would consume one small hosted Windows job per qualifying CI event. Enabling a required status in repository rules is a maintainer rollout step, not a consequence of adding workflow YAML. Users of existing releases get no new assets, commands or configuration. Windows GUI support, a Windows installer, package-manager publication and a port of the CLI or `serve` are not deliverables here.

## Release note

Contributors can validate the explicitly ported parts of Agent Marketplace from source on native Windows. Windows is not a released platform; official downloads remain for macOS and Linux.
