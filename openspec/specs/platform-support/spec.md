# platform-support Specification

## Purpose

Define filesystem boundary guarantees, including Windows behavior developed and verified through source contributions, without claiming Windows release or CLI support.

## Requirements

### Requirement: Filesystem boundaries on Windows

Operations performed by the Windows filesystem boundary below an authorized root SHALL stay bound to the directory they captured, so that renaming or replacing a path after capture cannot redirect the operation. Symbolic links, directory junctions, mount points, and every other reparse point at a path component below the root or at an output leaf SHALL be treated as unsafe links and MUST NOT be followed. The operation MUST be refused with the diagnostic code that the same condition produces on other platforms, and the link and everything it targets MUST be preserved. A regular file with more than one hard link MUST be refused as an output leaf. Path components that Windows interprets specially MUST be refused: device names such as `NUL`, `CON`, `COM1`, and the superscript forms `COM¹` and `LPT³`, alternate data stream syntax (`name:stream`), and names ending in a dot or a space. Refusal MUST NOT create staging residue. Caller-owned staged files MUST be preserved on refusal. Symbolic-link aliases of harness roots and of user configuration files, which other platforms honor under their link policies, are not honored on Windows and MUST be refused as unsafe links.

Windows handle-derived generation checks detect changes in file identity, size, last-write time, mode, or link count. These metadata checks do not guarantee detection of an in-place content edit that leaves all those fields unchanged.

Windows publication to a destination captured as absent MUST commit without replacement. Windows publication MUST rename a handle to the same staged file it validated and flushed. A Windows replacement rename MUST refuse a reparse point or a multiply linked regular file observed at the destination before rename. The precheck does not guarantee detection of a concurrent replacement between inspection and the rename.

#### Scenario: Directory junction below a harness root is refused

- **WHEN** the filesystem boundary opens, creates, or removes a path below a harness target root on Windows, and that path is a directory junction to another directory
- **THEN** the boundary refuses it as an unsafe path without following the junction
- **AND** the junction and the contents of its target are unchanged
- **AND** no staging file remains in either directory

#### Scenario: Machine harness root alias is refused

- **WHEN** the filesystem boundary checks or prepares a Windows machine-scope harness destination whose root is a directory junction or symlink, including when that root is also the supplied machine scope
- **THEN** it refuses the root as an unsafe path without following the alias
- **AND** the alias and its target are unchanged

#### Scenario: Hard-linked output is refused

- **WHEN** the filesystem boundary opens a regular file on Windows that has a second hard link elsewhere
- **THEN** the boundary refuses it as an unsafe file, and neither name is replaced or modified
- **AND** both names keep their original bytes

#### Scenario: Windows publication refuses a replaced staged file

- **WHEN** a Windows publication finds a different file under the staged name after flushing the original
- **THEN** publication fails with a generation conflict
- **AND** the destination remains absent and both staged files retain their bytes

#### Scenario: Windows rename and unlink refuse observed hard links

- **WHEN** a Windows unlink or rename observes a multiply linked regular file at the leaf it would remove, move, or replace
- **THEN** the operation refuses the leaf as an unsafe file
- **AND** all existing names and bytes are preserved

#### Scenario: Windows publication preserves a late-arriving destination

- **WHEN** a Windows publication captured the destination as absent and a regular file appears there after verification but before the rename
- **THEN** publication fails with a generation conflict
- **AND** the destination and staged file both keep their original bytes

#### Scenario: Windows rename refuses observed reparse points

- **WHEN** a Windows rename opens a reparse point as its source or observes one as its replacement destination
- **THEN** it refuses the rename as an unsafe path
- **AND** the source, reparse point, and its target remain unchanged

#### Scenario: Windows-special names are refused

- **WHEN** the filesystem boundary is asked to open, create, rename, or remove an entry named `nul.txt`, `report:stream`, `notes.`, `COM¹.txt`, `COM¹ .txt`, or `LPT³.log` on Windows
- **THEN** the boundary refuses the name as an unsafe path
- **AND** no entry is created, renamed, or removed

### Requirement: Unix no-follow opens retain final-component refusal

On Unix, a trailing slash in a no-follow open MUST require a directory without following a symlink at the final named component. The slash-only filesystem root remains openable as a directory.

#### Scenario: Trailing slashes do not follow the final symlink

- **WHEN** a caller uses a blocking or nonblocking no-follow open on a path ending in slashes
- **THEN** a directory symlink at the final named component is refused with the link error, even if its target is a directory
- **AND** the link and its target remain unchanged
- **AND** actual directories open for reading, while regular files and missing entries cannot be truncated or created through the trailing-slash form
