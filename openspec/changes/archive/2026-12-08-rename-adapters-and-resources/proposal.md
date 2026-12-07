# Change: Rename target profiles and packages to adapters and resources, and improve trust UX

## Why

Calling declarative app integrations "target profiles" while exposing them under `agent-marketplace target` overloaded the word "target" (which already means any destination app in `targets:`/`harnesses:`), confused "profile" with user settings presets, and introduced a competing "package" vs "resource" vocabulary for users. In addition, `target approve` dumped raw internal JSON to stderr without explaining what directories or commands were being authorized, and `verify`/`retire` forced users to copy 64-character SHA-256 installation IDs even when only one installation existed.

## What Changes

- Rename the CLI command surface from `agent-marketplace target ...` to two focused command groups:
  - `agent-marketplace adapter list|show|trust|enable|disable|retire`
  - `agent-marketplace resource validate|pack|verify`
- Replace the raw JSON trust prompt in `adapter trust` with a scannable human-readable permission summary (`May write:`, `May run:`, `Selected:` resource counts, and `Next:` guidance), add an optional `--enable` flag to trust and enable in one confirmed step, and preserve `--json` for structured output.
- Allow `resource verify` to infer the active installation ID when `--installation` is omitted, and allow `adapter retire` to accept an unambiguous `<adapter-id>` in addition to an exact 64-character installation ID.
- Show selected resource counts and clearer trust statuses (`trusted`, `pending-trust`, `not-selected`, `adapter-unavailable`) in `adapter list` and the TUI.
- Rename schemas, registry layout, wire format, OpenAPI, and web UI consistently to **adapters** and **resources**:
  - YAML `apiVersion`s: `agent-marketplace.io/adapter/v1` and `agent-marketplace.io/resource-import/v1`
  - Manifest/sidecar/identity field: `adapter_id` (replacing `target_id`), `adapter_digest` (replacing `profile_digest`), `adapter_identity` (replacing `profile_identity`)
  - Registry layout: `adapters/<adapter-id>.yaml` and `resources/<adapter-id>/<local-kind>/<name>/`
  - Consumer organization pre-trust key: `adapter_pretrusts`
  - Marketplace operator config keys: `adapter_assessments` and `host_resource_assessment_adapters`
  - Marketplace wire vocabulary: kind `adapter`, feature header `adapter-place-v1`, inspection paths `ADAPTER.yaml` and `ADAPTER-RESOURCE.json`

## Capabilities

### Modified Capabilities

- `target-profile-inspection`: Rename to `adapter list` / `adapter show`, expose selected resource counts and `trusted`/`pending-trust`/`adapter-unavailable` statuses.
- `target-profile-import`: Rename to `resource validate` / `resource pack`, `agent-marketplace.io/resource-import/v1`, `adapter_id`, and `resources/<adapter-id>/<local-kind>/<name>/`.
- `target-profile-place`: Rename CLI (`adapter trust|enable|disable|retire`, `resource verify`), human-readable trust prompt + `--enable`, inferred installation IDs, `agent-marketplace.io/adapter/v1`, `adapters/` & `resources/` registry layout, and `adapter_pretrusts`.
- `marketplace-api`: Rename virtual kind to `adapter`, feature flag to `adapter-place-v1`, and inspection primary paths to `ADAPTER.yaml` / `ADAPTER-RESOURCE.json`.
- `marketplace-runtime-configuration`: Rename operator config keys to `adapter_assessments` and `host_resource_assessment_adapters`.

## Impact

- `cmd/agent-marketplace/`, `internal/targetprofile/`, `internal/config/`, `internal/lockfile/`, `internal/ownership/`, `internal/pipeline/`, `internal/tui/`, `pkg/marketplace/`, `api/openapi.yaml`, `web/`, `e2e/`, `tools/tui-qa/`, `site/docs/`, `skills/`

## Release note

Renamed target profiles and packages to **adapters** and **resources** across the CLI (`agent-marketplace adapter` and `agent-marketplace resource`), YAML schemas (`agent-marketplace.io/adapter/v1`, `agent-marketplace.io/resource-import/v1`), registry directories (`adapters/`, `resources/`), OpenAPI, and web UI, with a human-readable `adapter trust [--enable]` prompt and automatic installation ID inference for `resource verify` and `adapter retire`.
