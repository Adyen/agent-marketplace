# Design

## Context

`internal/fsboundary` enforces directory containment, link refusal, generation verification, and atomic publication below captured roots. On Unix it relies on `openat` file descriptors and `stat` device/inode/link-count fields. Windows `os.FileInfo` lacks file IDs and link counts, and path-based Win32 APIs follow junctions, mount points, and symlinks or misinterpret device names and alternate data streams.

## Goals / Non-Goals

**Goals:**
- Keep Windows containment, link refusal, and publication handle-relative. Verify file generations using handle identity and the available metadata; a same-size in-place edit with unchanged metadata is not guaranteed to be detected.
- Refuse symlinks, directory junctions, mount points, and unhandled reparse points on Windows without following them.
- Refuse hard-linked output leaves and Windows-special path components (`NUL`, `CON`, `name:stream`, trailing dots/spaces).
- Keep macOS and Linux behavior identical.

**Non-Goals:**
- CLI profile/organization trust, Devin machine-scope handling, materialization mode defaults, Git CRLF acquisition, or release packaging. This source contribution does not enable official Windows distribution.
- Honoring symlinks under `LinkPolicyUser` or `LinkPolicyRepository` on Windows (Windows fails closed on all links).

## Decisions

- **Handle-relative `NtCreateFile` traversal:** Open one path component at a time relative to the captured parent handle with `FILE_OPEN_REPARSE_POINT` and `FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE`, so renaming an ancestor directory keeps operations bound to the captured object.
- **Handle-derived `Identity`:** Read volume serial, 128-bit `FileIdInfo`, link count, size, attributes, and timestamps from open handles rather than `os.FileInfo`. `SourceFS.Stat` compares the handle-derived identity returned by `openLeaf`.
- **Read-only staged flush:** When `Destination.Publish` flushes a staged file carrying `FILE_ATTRIBUTE_READONLY`, `syncFile` temporarily clears the read-only attribute via a handle opened for `FILE_WRITE_ATTRIBUTES`, flushes buffers, and restores the read-only bit on the current attribute mask. Windows does not provide an atomic single-bit update here, so an unrelated attribute write between the mask read and write can still race.
- **Attempt-scoped `DirectoryCreations`:** On Windows, retain a parent handle and the directory handle returned by creation so refusal can roll back still-empty directories without deleting replacements. On Unix, `mkdirat` returns no handle and the first open can capture a replacement, so no directory is recorded for rollback. Unix leaves those directories untouched.
- **Native witnesses:** Run required NTFS behaviors through the existing Windows contribution check. The harness delegates destination capture to a dependency-light package so the witness runs against the production policy without requiring a Windows build of the rest of the harness. A real junction reported as a link exercises alias handling without requiring symlink privileges; a directory symlink test supplements it where supported.
- **Special filenames:** Refuse superscript `COM` and `LPT` names at the Windows filesystem boundary, without changing installed-name validation in v4 configs. For the Windows device match, trim spaces before the extension.
- **Machine scope equal to the harness root:** On Windows, capture the authored root below its parent to inspect the named entry without canonicalizing it into a junction or symlink target.
- **Unix trailing slashes:** Convert the trailing-slash directory requirement to `O_DIRECTORY` without resolving the path, preserving `O_NOFOLLOW` at the final named entry.
