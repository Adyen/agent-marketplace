# Change: Consumer ergonomics for adapter discovery, install, verification, and retirement

## Why

Installing and managing an adapter resource currently requires manual HTTP headers to search, hand-editing YAML with two SHA-256 digests, and a separate trust and enable sequence before syncing. Verification and retirement should identify the installation without guessing which root to use.

## What Changes

- Advertise `adapter-place-v1` in `agent-marketplace search` so adapters and scoped resources appear in CLI search output.
- Support scoped adapter resources in `agent-marketplace install` as a guided flow: lock the selection, prompt for trust if needed, enable the adapter, and sync.
- Let `resource verify` and `adapter retire` use a sole recorded installation and list candidate IDs when the selection is ambiguous. Explicit IDs remain supported.
- Let `sync` run with enabled adapters but no coding-agent harnesses.

## Capabilities

### Modified Capabilities

- `target-profile-place`: Guided resource installation and discovery, installation disambiguation, and adapter-only sync.

## Impact

- `cmd/agent-marketplace/search.go`, `install.go`, `target.go`, `sync.go`
- `internal/pipeline/`, `internal/marketplace/`
- Consumer tutorial, adapter how-to guide, and CLI reference.

## Release note

Search now shows Marketplace adapters and their resources. Install an adapter resource directly from the CLI, with a terminal trust prompt if needed, and sync without configuring a coding-agent harness. Verification and retirement use the sole recorded installation or list IDs to choose from when more than one exists.
