# Proposal

## Why

Native mod authors should not have to commit a second copy of their files to make them discoverable. An adapter already defines permitted delivery. Let it also describe how to recognize a source layout without running a repository installer.

## What Changes

- Allow explicitly selected adapters to declare bounded, read-only source rules. Support hosted mirror roots and direct Git and directory sources.
- Map native Herdr mod collections, plugin directories and standalone mods to validated resources with their own source evidence, helpers and shortcuts.
- Preserve curated packages, existing harness discovery and all approval, containment and ownership checks.

## Capabilities

### New Capabilities

- `native-adapter-ingestion`: declarative source discovery and validation across source types.

### Modified Capabilities

- `marketplace-runtime-configuration`: bind a registry root to its configured adapter for native discovery.
- `consumer-config-format`: opt in to native discovery on a direct source.

## Impact

Adapter and source declarations, catalog discovery, exact snapshot acquisition, mirror refresh, direct resolution, inspection and documentation. No upstream repository changes or new executable extension mechanism.

## Release note

You can select an adapter to discover native resources directly from Git, a directory or a mirrored Marketplace registry. The Herdr App adapter recognizes native mods without requiring a second curated copy.
