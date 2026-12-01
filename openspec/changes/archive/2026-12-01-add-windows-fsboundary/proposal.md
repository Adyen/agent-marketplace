# Proposal

## Why

Windows is a source-contribution target, not a supported release platform. Every filesystem operation below an authorized root in `internal/fsboundary` was implemented only for Unix via `openat` descriptors and POSIX stat identities. Without a native Windows implementation, Windows builds cannot enforce directory containment, junction and reparse-point refusal, hard-link checks, or Windows-special name validation.

## What Changes

- Split `internal/fsboundary` into shared boundary logic and small platform primitive layers (`os_unix.go` and `os_windows.go`).
- Implement handle-relative `NtCreateFile` traversal and leaf operations on Windows with `FILE_OPEN_REPARSE_POINT`, refusing symlinks, junctions, mount points, and unhandled reparse points.
- Derive `Identity` from open file/directory handles on Windows (128-bit file ID, volume serial number, link count, size, mode, timestamps) and reject hard-linked output leaves.
- Refuse Windows-special path names (device names, alternate data streams, trailing dots/spaces), add attempt-scoped `DirectoryCreations` tracking, and add Windows boundary helpers (`NativeRoot`, `OpenNoFollow`, `TryLock`, `SyncDirectory`, `RootDirectory`, `OwnedPrivately`).
- Keep POSIX scripts LF in Windows checkouts and extend the existing native Windows contributor gate with filesystem-boundary and machine root capture witnesses. Full Windows CLI compatibility and release approval are out of scope.

## Capabilities

### New Capabilities

- `platform-support`: filesystem boundaries on Windows (handle-bound containment, reparse-point refusal, hard-link refusal, and Windows-special name rejection).

## Impact

Affects `internal/fsboundary`, harness destination capture, the Windows contributor witness declaration and guide, and `.gitattributes`. Uses `golang.org/x/sys/windows` from the existing direct `golang.org/x/sys` dependency. No consumer configuration, lockfile, or CLI behavior changes on macOS or Linux.

## Release note

none — internal filesystem boundary foundation for native Windows source contributions; no Windows releases are enabled.
