## Why

OpenCode hooks are installed as `hooks/agent-marketplace/<name>.json`. Hook names such as `PreToolUse-command` come from the event and position, so two registries often share them. Both declarations were written to the same path, one hook was lost, and sync reported success (#806). Every other harness installs both.

## What Changes

- The first provider of a name keeps `<name>.json`. Each other provider with a different hook gets `<name>.<key>.json`, with a key derived from its source like its hook support directory.
- Equal declarations are installed once.
- The name of a declaration does not depend on whether another provider's hook compiles, so a refused hook keeps its installed file.

## Release note

OpenCode now installs both hooks when two registries provide different hooks with the same name. Before, one of them was silently lost.

## Capabilities

### Modified Capabilities

- `opencode-hooks`: same-named hooks from different sources keep separate declarations.

## Impact

`internal/materialize`. Installations without same-named hooks keep their files and bytes. Other harnesses are unchanged.
