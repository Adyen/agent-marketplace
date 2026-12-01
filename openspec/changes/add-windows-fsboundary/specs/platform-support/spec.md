## ADDED Requirements

### Requirement: Filesystem boundaries on Windows

On Windows, every operation Agent Marketplace performs below an authorized root (materialization, ownership and backup publication, configuration and lock publication, and state and lock files) SHALL stay bound to the directory it captured, so that renaming or replacing a path after capture cannot redirect the operation. Symbolic links, directory junctions, mount points, and every other reparse point at a path component below the root or at an output leaf SHALL be treated as unsafe links and MUST NOT be followed. The operation MUST be refused with the diagnostic code that the same condition produces on other platforms, and the link and everything it targets MUST be preserved. A regular file with more than one hard link MUST be refused as an output leaf. Path components that Windows interprets specially MUST be refused: device names such as `NUL`, `CON`, and `COM1`, alternate data stream syntax (`name:stream`), and names ending in a dot or a space. Refusal MUST NOT leave staging residue. Symbolic-link aliases of harness roots and of user configuration files, which other platforms honor under their link policies, are not honored on Windows and MUST be refused as unsafe links.

#### Scenario: Directory junction below a harness root is refused

- **WHEN** the filesystem boundary opens, creates, or removes a path below a harness target root on Windows, and that path is a directory junction to another directory
- **THEN** the boundary refuses it as an unsafe path without following the junction
- **AND** the junction and the contents of its target are unchanged
- **AND** no staging file remains in either directory

#### Scenario: Hard-linked output is refused

- **WHEN** the filesystem boundary opens a regular file on Windows that has a second hard link elsewhere
- **THEN** the boundary refuses it as an unsafe file, and neither name is replaced or modified
- **AND** both names keep their original bytes

#### Scenario: Windows-special names are refused

- **WHEN** the filesystem boundary is asked to open, create, rename, or remove an entry named `nul.txt`, `report:stream`, or `notes.` on Windows
- **THEN** the boundary refuses the name as an unsafe path
- **AND** no entry is created, renamed, or removed
