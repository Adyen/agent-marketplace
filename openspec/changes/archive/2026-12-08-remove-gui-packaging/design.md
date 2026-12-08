# Design

## Context

The stable release job currently waits for GUI package, smoke, signability, matrix, and updater jobs, then adds their artifacts before checking the release payload. The payload checker also accepts the GUI matrix. See `specs/gui-distribution/spec.md` for the new contract.

## Goals / Non-Goals

**Goals:**

- Keep tagged release publication limited to the existing CLI binaries and checksum ledger.
- Keep selected pull-request and merge-queue GUI packaging and validation, plus local packaging targets.
- Keep release notes, the immediate pre-upload payload guard, release publication, and Homebrew publication.

**Non-Goals:**

- Change GUI packaging, launch, signing, updater, or native-event behavior.
- Remove installer/updater code or local GUI package targets.

## Decisions

- Restrict the six GUI distribution jobs to selected pull-request and merge-queue events. Keep `gui-linux-native-events` unchanged because it is not a packaging job or release dependency.
- Remove GUI jobs from the release dependency list and remove the release steps that copy CLI output, download GUI artifacts, and assemble GUI assets. Keep `make release`, notes, the final payload guard, release action, and Homebrew.
- Build the release validator's allowed asset list from the four existing CLI names only. Keep its exact directory-set check and strict checksum-ledger validation so extra files and entries remain unauthorized. Remove the `compare-cli` interface and helpers, which only supported the deleted assembly step.
- Add the workflow and payload regression witnesses first, run the prescribed focused tests to observe the failures, then implement the workflow and validator changes.

## Risks / Trade-offs

- **Risk:** A later GUI release could accidentally reintroduce public packaging without an explicit policy change. **Mitigation:** The workflow witness requires all six distribution jobs to use the PR/merge-queue-only condition, and the payload witness rejects even checksum-valid GUI packages.
- **Risk:** Removing the GUI dependency could weaken contributor checks. **Mitigation:** The GUI jobs and their existing package, smoke, signability, and updater checks remain selected for GUI changes in pull-request and merge-queue workflows.
