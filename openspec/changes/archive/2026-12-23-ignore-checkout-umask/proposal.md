## Why

Git stores only whether a file is executable. The other permission bits come from the umask of whoever clones a repository or switches branches. Ownership digests recorded all of them, so a checkout with a umask other than 022, such as the Ubuntu and Fedora default of 002, made untouched output look locally edited. Sync then refused hook support and plugin updates, kept old skills and subagents, and rewrote the committed materialization manifest.

## What Changes

Record and compare only the executable permission when deciding whether regular output is unchanged. Keep accepting digests recorded by earlier releases.

## Capabilities

### Modified Capabilities

- `materialization`: checkout permissions no longer count as a local edit.

## Impact

Manifests keep their format. Entries from Git sources already used 0644 and 0755 and do not change. An entry from a directory source checked out under another umask keeps its digest until its content changes. An older client under that umask then no longer recognizes the new entry, so it reports a collision on the next content change until it is upgraded. Linked cache comparison still uses every permission bit.

## Release note

Updates now apply to committed skills, subagents, hook scripts and plugin files after a clone or branch switch on machines whose umask is not 022, such as Ubuntu and Fedora. Teammates with different umasks no longer rewrite `.agents/materialization-manifest.yaml` for each other. Upgrade every client that syncs a shared repository: older ones keep the previous behavior.
