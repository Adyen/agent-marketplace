# Design

## Context

`internal/fsboundary` enforces directory containment, link refusal, generation verification, and atomic publication below captured roots. On Unix it relies on `openat` file descriptors and `stat` device/inode/link-count fields. Windows `os.FileInfo` lacks file IDs and link counts, and path-based Win32 APIs follow junctions, mount points, and symlinks or misinterpret device names and alternate data streams.

## Goals / Non-Goals

**Goals:**
- Enforce the exact same containment, link refusal, generation-conflict, and atomic-publication invariants on Windows via handle-relative `NtCreateFile`.
- Refuse symlinks, directory junctions, mount points, and unhandled reparse points on Windows without following them.
- Refuse hard-linked output leaves and Windows-special path components (`NUL`, `CON`, `name:stream`, trailing dots/spaces).
- Keep macOS and Linux behavior identical.

**Non-Goals:**
- CLI profile/organization trust, Devin machine-scope handling, materialization mode defaults, Git CRLF acquisition, or release packaging (handled in follow-up changes).
- Honoring symlinks under `LinkPolicyUser` or `LinkPolicyRepository` on Windows (Windows fails closed on all links).

## Decisions

- **Handle-relative `NtCreateFile` traversal:** Open one path component at a time relative to the captured parent handle with `FILE_OPEN_REPARSE_POINT` and `FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE`, so renaming an ancestor directory keeps operations bound to the captured object.
- **Handle-derived `Identity`:** Read volume serial, 128-bit `FileIdInfo`, link count, size, attributes, and timestamps from open handles rather than `os.FileInfo`. `SourceFS.Stat` compares the handle-derived identity returned by `openLeaf`.
- **Read-only staged flush:** When `Destination.Publish` flushes a staged file carrying `FILE_ATTRIBUTE_READONLY`, `syncFile` temporarily clears the read-only attribute via a handle opened for `FILE_WRITE_ATTRIBUTES`, flushes buffers, and restores the exact original attributes.
- **Attempt-scoped `DirectoryCreations`:** Track only directories created by an attempt using retained parent/directory handles so callers can safely remove only still-empty created directories on refusal without following replacements.
