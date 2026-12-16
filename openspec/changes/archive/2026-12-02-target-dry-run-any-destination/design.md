# Design: Allow `target dry-run --destination` preview outside profile allowed bases

## Context

`PreviewLocalPlaceImport` validates `--destination` using the same root-base admission check used by `target approve` and `sync`. That check protects write paths from profiles or overrides pointing outside `$HOME` or `$XDG_CONFIG_HOME`, but in a read-only dry-run it blocks standard temporary directories (`mktemp -d`).

## Decisions

- **Read-only preview accepts any existing clean directory:** For `target dry-run --destination`, verify the destination is an existing directory (resolving symlinks safely) without refusing solely because it sits outside the profile's `allowed_bases`.
- **Ownership lookup:** When the destination matches an existing canonical state record, read it as before; when it is an arbitrary scratch directory with no ownership record, treat every existing file inside it as unowned so unowned collisions still refuse the whole package.
- **Write paths unchanged:** `target approve`, `sync`, and `target retire` keep strict `allowed_bases` enforcement.
