# Proposal

## Why

The maintainers have agreed to support Windows as a target platform for the agent-marketplace CLI. Every filesystem operation below an authorized root in `internal/fsboundary` was implemented only for Unix via `openat` descriptors and POSIX stat identities. Without a native Windows implementation, Windows builds cannot enforce directory containment, junction and reparse-point refusal, hard-link checks, or Windows-special name validation.

## What Changes

- Split `internal/fsboundary` into shared boundary logic and small platform primitive layers (`os_unix.go` and `os_windows.go`).
- Implement handle-relative `NtCreateFile` traversal and leaf operations on Windows with `FILE_OPEN_REPARSE_POINT`, refusing symlinks, junctions, mount points, and unhandled reparse points.
- Derive `Identity` from open file/directory handles on Windows (128-bit file ID, volume serial number, link count, size, mode, timestamps) and reject hard-linked output leaves.
- Refuse Windows-special path names (device names, alternate data streams, trailing dots/spaces), add attempt-scoped `DirectoryCreations` tracking, and add Windows boundary helpers (`NativeRoot`, `OpenNoFollow`, `TryLock`, `SyncDirectory`, `RootDirectory`, `OwnedPrivately`).
- Keep `CODING_STANDARDS.md`, `README.md`, `site/docs/install.md`, and `.gitattributes` aligned with Windows development. Remaining CLI layers (profile/trust, materialization defaults, hooks, Git CRLF, and release packaging) follow in separate changes.

## Capabilities

### New Capabilities

- `platform-support`: filesystem boundaries on Windows (handle-bound containment, reparse-point refusal, hard-link refusal, and Windows-special name rejection).

## Impact

Affects `internal/fsboundary`, repository documentation, and `.gitattributes`. Uses `golang.org/x/sys/windows` from the existing direct `golang.org/x/sys` dependency. No consumer configuration, lockfile, or CLI behavior changes on macOS or Linux.
