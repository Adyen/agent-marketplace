# Design: Rename target profiles and packages to adapters and resources

## CLI structure and UX

- `agent-marketplace adapter` owns machine-level adapter inspection, trust, enablement, and retirement:
  - `adapter list [--json]` prints `ADAPTER`, `SOURCE`, `REVISION`, `RESOURCES`, and `STATUS` (`not-selected`, `pending-trust`, `trusted`, `adapter-unavailable`).
  - `adapter show <adapter-id> [--json]` prints adapter metadata and full `agent-marketplace.io/adapter/v1` YAML.
  - `adapter trust <adapter-id> [--enable] [--json]` prints a human-readable trust summary to stderr (`Adapter`, `Target dir`, `May write`, `May run` with exact argv templates, and `Selected` resource count breakdown), requires typing `yes` in a TTY (still rejecting `--yes` and non-TTY input), re-verifies the binding before recording, optionally enables `<adapter-id>` in user config when `--enable` is set, and prints `Next:` commands.
  - `adapter enable <adapter-id>` / `adapter disable <adapter-id>` toggle `<adapter-id>` in user `harnesses:`/`targets:`.
  - `adapter retire <adapter-id-or-installation-id>` resolves a unique recorded installation when given an `<adapter-id>`, or uses the exact 64-char installation ID.
- `agent-marketplace resource` owns resource authoring and verification:
  - `resource validate --adapter <file|builtin:<id>> (--source <dir> --import <file> | --resource <curated-dir>) [--destination <dir>] [--json]`
  - `resource pack --adapter <file|builtin:<id>> --source <dir> --import <file> --out <registry-dir>` writes to `resources/<adapter-id>/<local-kind>/<name>/` and safely creates shared parent directories without racing concurrent invocations.
  - `resource verify <adapter-id>.<local-kind>/<name> [--installation <id>]` infers the current trusted installation ID for `<adapter-id>` when `--installation` is omitted.

## Schema, registry, and wire vocabulary

- Adapter YAML: `apiVersion: agent-marketplace.io/adapter/v1`, stored at `adapters/<adapter-id>.yaml`.
- Import manifest YAML: `apiVersion: agent-marketplace.io/resource-import/v1`, with `adapter_id`.
- Curated sidecar (`agent-marketplace.yaml`): `adapter_id`, stored under `resources/<adapter-id>/<local-kind>/<name>/`.
- Identity & binding keys: `adapter_id`, `adapter_digest`, `adapter_identity`.
- Organization pre-trusts: `adapter_pretrusts` in `/etc/agent-marketplace/config.yaml`.
- Marketplace operator config: `adapter_assessments` and `host_resource_assessment_adapters`.
- Marketplace API / Web UI: virtual kind `adapter`, feature header `X-Agent-Marketplace-Features: adapter-place-v1`, inspection paths `ADAPTER.yaml` and `ADAPTER-RESOURCE.json`.
