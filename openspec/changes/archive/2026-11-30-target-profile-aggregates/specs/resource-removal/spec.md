## ADDED Requirements

### Requirement: Removing a target-profile package selectively retires owned aggregate entries

When a target-profile package is deselected or removed, Agent Marketplace SHALL prune only aggregate entries proven owned by that package whose current on-disk value matches its recorded digest, preserve edited and unmanaged entries byte-for-byte, and clear any ceded tombstones recorded for that package.

#### Scenario: Package removal prunes unchanged entries and clears ceded tombstones
- **WHEN** a user removes a target-profile package that owns one unchanged aggregate entry and has one previously ceded aggregate entry
- **THEN** `sync` MUST prune the unchanged owned entry, leave the user's edited entry untouched, and clear the package's ceded tombstone so a later reinstall evaluates disk state fresh
