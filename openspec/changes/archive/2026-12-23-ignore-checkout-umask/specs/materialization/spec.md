## ADDED Requirements

### Requirement: Checkout permissions do not revoke ownership

Git restores only whether a file is executable; the remaining permission bits follow the umask of the checkout. Agent Marketplace MUST record and compare only the executable permission when it decides whether a regular output it installed is unchanged. This applies to file-mode files and directory trees, hook support files and plugin output, in update, removal, read-only checking and return to symlinks. A difference in any other permission bit MUST NOT be reported as a local edit or pending write, and MUST NOT rewrite the output or the materialization manifest. A sync that leaves output unchanged MUST keep a recorded digest that still describes it. A change to bytes, tree membership, file type or executable permission MUST still revoke ownership. Comparison of linked cache content MUST keep using every permission bit.

#### Scenario: Updates apply after a checkout under another umask

- **WHEN** a repository commits installed output, a user switches branches with umask 022, 002 or 077, and the registry then publishes new content
- **THEN** read-only checking before the update MUST report in sync, updating MUST install the new skill, subagent, hook support and plugin content, and later deselection MUST remove it

#### Scenario: Teammates with different umasks share one manifest

- **WHEN** a teammate with another umask clones and syncs a repository whose installed output is unchanged
- **THEN** sync MUST succeed without a collision and without changing tracked files when the materialization manifest is committed, or when hook support is the only committed regular output and the manifest is not

#### Scenario: Executable permission change remains a local edit

- **WHEN** a user adds or removes the executable permission of an installed regular file and the registry then publishes new content
- **THEN** sync MUST preserve that file and report it as a local edit

#### Scenario: Digests from earlier releases keep proving ownership

- **WHEN** the manifest holds a digest that an earlier release recorded with every permission bit, and the output still has those bytes and permissions
- **THEN** an unchanged sync MUST keep that digest, and an update MUST replace the output and record a digest that does not depend on the umask

## MODIFIED Requirements

### Requirement: Portable regular output digests validate opened-file authority

Agent Marketplace portable ownership hashing of regular output leaves MUST read through a captured parent/destination and validate a regular singly-linked nonblocking opened file against its observed and captured full identity. Streaming MUST be bounded by captured size and reject opened-state or target-generation changes through the read. Unsafe regular leaves MUST retain typed refusal before those bytes establish replacement/adoption/pruning authority, preserving installed/external bytes and generations on the refused native update. Valid regular leaves MUST retain the existing digest encoding, executable permission and payload semantics without new absolute processing budgets or whole-file buffering. Directory enumeration, structural symlink hashing and mutation generation checks remain separate contracts; no whole-tree snapshot is introduced.

#### Scenario: Portable output digest refusal preserves native generation

- **WHEN** a valid native portable installation's regular payload becomes multiply linked before its ownership digest is consulted for an update
- **THEN** materialization MUST report a coded refusal and retain the filesystem error identity without replacing native/external generations or changing manifest bytes, while valid regular digest encoding remains compatible

### Requirement: Portable tree digest traversal retains captured directory authority

Agent Marketplace portable ownership tree digests MUST enumerate and descend through captured directories, not independently reopened directory pathnames. Observed/captured directory identity and state MUST remain validated through enumeration and descendant reads, and parent-relative entry generations MUST be rechecked before accepting a digest. A replaced or retargeted directory MUST retain typed refusal and MUST NOT import foreign payload bytes. Legacy lexical ordering, relative paths, executable permissions, regular bytes and structural symlink text MUST remain compatible; structural symlinks MUST NOT be followed for payload hashing. No new absolute processing budget, whole mutable-tree atomic snapshot or publication/removal transaction is introduced.

#### Scenario: Portable tree digest refuses replaced directory authority

- **WHEN** a directory classified for portable ownership hashing is replaced or retargeted before enumeration
- **THEN** digesting MUST retain a filesystem refusal without accepting foreign bytes or changing external generations, while valid ordered and structural-link digest controls remain compatible
