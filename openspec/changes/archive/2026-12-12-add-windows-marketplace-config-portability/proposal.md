# Proposal

## Why

The Marketplace administration configuration package uses Unix-only file flags to read OIDC session secrets. That prevents native Windows contributors from building the package and running its portable tests.

## What Changes

Use the shared filesystem boundary for bounded session-secret reads and add the portable secret-resolution test to the existing native Windows contribution check. Keep the Unix FIFO and symlink tests. This change does not enable Marketplace service or CLI distribution on Windows.

## Capabilities

### Modified Capabilities

- `windows-contributor-foundation`: extend the native witness slice to Marketplace administration configuration.

## Release note

none — extends source-only Windows contributor verification without enabling Windows releases.
