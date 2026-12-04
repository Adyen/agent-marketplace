## 1. Platform primitives and Windows boundary

- [x] 1.1 Separate `internal/fsboundary` into shared boundary logic and `os_unix.go` primitives without changing macOS/Linux behavior.
- [x] 1.2 Implement `os_windows.go` and `native_root_windows.go` with handle-relative `NtCreateFile`, reparse-point refusal, handle-derived identities, hard-link rejection, Windows-special name validation, read-only staged file flushing, and `DirectoryCreations` tracking.
- [x] 1.3 Add Windows boundary tests covering junctions, unhandled reparse points, hard-linked outputs, special names, renamed parents, read-only staged publication, and `SourceFS.Stat`.
- [x] 1.4 Extend the native Windows contributor gate with non-skipping boundary and destination capture witnesses, retaining the JSONC witnesses.
