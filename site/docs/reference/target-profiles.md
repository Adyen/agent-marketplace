# Target profiles reference

This page specifies the file formats used by target profiles, local import manifests, curated registry packages, and organization target preapprovals.

## Name grammar

Target profile and package identifiers follow strict ASCII rules:

| Identifier | Pattern | Length |
|---|---|---|
| `target_id` | `^[a-z][a-z0-9-]*$` | 1 to 64 bytes |
| `<local-kind>` | `^[a-z][a-z0-9-]*$` | 1 to 64 bytes |
| `name` | `^[a-z0-9][a-z0-9._-]*$` | 1 to 128 bytes |

- In profile sidecars, import manifests, and Marketplace HTTP routes, a scoped package kind uses a slash: `<target_id>/<local-kind>` (for example `herdr-app/mod`).
- In consumer v4 configuration locators and CLI arguments (such as `target verify`), a scoped package kind uses a dot: `<target_id>.<local-kind>` (for example `herdr-app.mod/night-light`).

## Target profile (`target-profile/v1`)

A target profile is a single strict YAML mapping document (maximum 4 MiB). Unknown fields, duplicate keys, aliases, and merge keys are rejected. In a Git or local-directory registry, place profiles at `profiles/<target-id>.yaml`.

### Minimal example

```yaml
apiVersion: agent-marketplace.io/target-profile/v1
id: sample-app
label: Sample App
platforms: [macos, linux]
roots:
  user:
    override: SAMPLE_APP_HOME
    default:
      macos: {base: home, path: .config/sample-app}
      linux: {base: xdg-config, path: sample-app}
    allowed_bases: [home, xdg-config]
kinds:
  mod: {deliver: place, into: [mods/]}
```

### Top-level fields

| Field | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `apiVersion` | string | yes | none | Must equal `agent-marketplace.io/target-profile/v1`. |
| `id` | string | yes | none | Target identifier (`target_id`). Must not collide with a compiled harness ID. |
| `label` | string | yes | none | Human-readable application name. |
| `platforms` | list of strings | yes | none | Supported operating systems (`macos`, `linux`). |
| `roots` | mapping | yes | none | Target root configuration. Contains `user`. |
| `host` | mapping | no | empty | Host executable, version probe, verified ranges, and shipped package names. |
| `checks` | map of strings to checks | no | empty | Named verification checks referenced by `kinds.<name>.verify`. |
| `aggregates` | map of strings to aggregates | no | empty | Named shared JSON aggregate files referenced by `kinds.<name>.aggregates`. |
| `kinds` | map of strings to kinds | yes | none | Supported local package kinds (`<local-kind>`). Must be non-empty. |

### `roots.user`

| Field | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `override` | string | no | none | Environment variable name (`^[A-Za-z_][A-Za-z0-9_]*$`) that overrides the default user root with an absolute canonical path. |
| `default` | map of platform to `{base, path}` | yes | none | Default root per platform in `platforms`. `base` is `home` or `xdg-config`; `path` is a relative path below that base. |
| `allowed_bases` | list of strings | yes | none | Permitted canonical base directories (`home`, `xdg-config`) for approval. |

### `host`

| Field | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `executable` | string | no | none | Host executable name resolved on `PATH` when `version_probe`, `checks`, or `deliver: register` commands are declared. |
| `version_probe` | mapping | no | none | `{argv: [string...], pattern: regex}` used to detect a three-component `MAJOR.MINOR.PATCH` host version. |
| `verified` | list of mappings | no | empty | Verified host version records: `{range, date, evidence}`. |
| `shipped` | map of kind to list of names | no | empty | Built-in package names shipped by the host app. Packages claiming these names are refused. |

### `checks.<name>`

| Field | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `scope` | string | yes | none | Check scope (for example `eager-package-load`). |
| `argv` | list of strings | yes | none | Literal command arguments passed to `host.executable`. May include `{subject}`. |
| `subject` | mapping | yes | none | `{under, component}` deriving `{subject}` from placed paths (for example `{under: mods, component: package-name}`). |

### `aggregates.<name>`

| Field | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `file` | string | yes | none | Target-root-relative path to the shared aggregate file (for example `keys.json`). |
| `format` | string | yes | none | Aggregate file format. Supported value: `json`. |
| `fragment` | string | yes | none | Expected fragment filename or logical fragment name. |
| `containers` | list of strings | yes | none | Non-empty allowlist of top-level JSON object keys (exact names or `prefix:*` wildcards). |
| `on_edit` | string | yes | none | Reconciliation policy when an owned entry is edited or deleted: `cede` or `restore`. |

### `kinds.<local-kind>`

| Field | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `deliver` | string | yes | none | Delivery mode: `place` or `register`. |
| `into` | list of strings | no | empty | Allowed target-root-relative destination directory prefixes (trailing `/`) for `place` packages. May be omitted when `aggregates` is non-empty. |
| `support_files` | list of strings | no | empty | Exact target-root-relative support file destinations permitted alongside `into`. |
| `aggregates` | list of strings | no | empty | Keys from top-level `aggregates` that packages of this kind may merge into. |
| `verify` | string | no | none | Key from top-level `checks` used for post-placement and `target verify` checks. |
| `identity` | mapping | `register` only | none | `{file, format, field}` locating the package registration ID (`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`). |
| `register` | list of strings | `register` only | none | Literal argv passed to `host.executable` to register a package. Must contain `{path}` as a standalone argument. |
| `unregister` | list of strings | `register` only | none | Literal argv passed to `host.executable` to remove a registration. Must contain `{id}` as a standalone argument. |
| `inventory` | mapping | `register` only | none | `{command, items, id, path}` querying live registrations from `host.executable`. |

## Built-in `herdr-app` profile

The CLI and Marketplace ship one built-in target profile, referenced as `herdr-app` or `builtin:herdr-app`. Inspect its exact bytes and digest offline with `agent-marketplace target show herdr-app`.

| Property | Value |
|---|---|
| Target ID | `herdr-app` |
| Platforms | `macos`, `linux` |
| Root override | `HERDR_APP_HOME` |
| Default root (macOS) | `~/.config/herdr-app` (`base: home`) |
| Default root (Linux) | `$XDG_CONFIG_HOME/herdr-app` (`base: xdg-config`) |
| Allowed bases | `home`, `xdg-config` |
| Host executable | `herdr-app` (`--version`, verified `>=1.0.0 <2.0.0`) |
| Checks | `initial-load`: `herdr-app check {subject}` for `mods/` package names |
| Aggregates | `keys` (`keys.json`, containers `global`, `terminal`, `layout:*`, `mod:*`, `on_edit: cede`); `programs` (`programs.json`, container `programs`, `on_edit: restore`) |
| Kinds (`deliver: place`) | `mod` (`mods/`, verify `initial-load`, `keys`), `layout` (`layouts/`, `mods/`, support `review-prompt.md`, `keys`), `theme` (`themes/`), `icons` (`icons/`, `programs`), `shortcuts` (`keys` only) |
| Shipped names | `mod`: `built-in-manager`; `layout`: `default` |

## Target import manifest (`target-import/v1`)

Used by `agent-marketplace target dry-run` and `agent-marketplace target pack` to validate local source files before curation. The manifest is a single strict YAML mapping (maximum 1 MiB).

```yaml
apiVersion: agent-marketplace.io/target-import/v1
target_id: sample-app
kind: sample-app/mod
name: hello
mappings:
  - source_path: mods/hello/main.js
    destination_path: mods/hello/main.js
display_files: [README.md]
metadata:
  manual_setup: [Review the app settings after import.]
```

| Field | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `apiVersion` | string | yes | none | Must equal `agent-marketplace.io/target-import/v1`. |
| `target_id` | string | yes | none | Must match the profile `id`. |
| `kind` | string | yes | none | Structured kind `<target_id>/<local-kind>`. |
| `name` | string | yes | none | Package name. Must not match `host.shipped[<local-kind>]`. |
| `mappings` | list of `{source_path, destination_path}` | conditional | empty | Required unless the kind has no `into` directories, declares `aggregates`, and `fragments` is non-empty. Paths are slash-separated relative paths with no `..` segments or symlinks. |
| `fragments` | list of `{aggregate, source_path}` | no | empty | JSON aggregate fragments bound to an aggregate declared on the kind. |
| `display_files` | list of strings | no | empty | Non-installed source files (such as `README.md`) preserved for display and reported as excluded with reason `display`. |
| `metadata` | mapping | no | empty | Optional `requires` (prerequisite entries) and `manual_setup` (list of human setup notes). |

## Curated registry package layout

Curated packages in a Git or local-directory registry live at:

```text
packages/<target-id>/<local-kind>/<name>/
├── agent-marketplace.yaml
├── payload/
│   └── <mapped files and aggregate fragments>
└── <optional display_files>
```

`agent-marketplace target pack` generates this directory and its `agent-marketplace.yaml` sidecar directly from a validated import manifest.

### Sidecar fields (`agent-marketplace.yaml`)

| Field | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `target_id` | string | yes | none | Target identifier matching `<target-id>` in the directory path. |
| `kind` | string | yes | none | Structured kind `<target-id>/<local-kind>` matching the directory path. |
| `name` | string | yes | none | Package name matching `<name>` in the directory path. |
| `files` | list of `{source_path, destination_path}` | conditional | empty | Payload files (`source_path` is relative to `payload/`). Required unless the kind is fragment-only and `fragments` is non-empty. |
| `fragments` | list of `{aggregate, source_path}` | no | empty | Aggregate fragment files (`source_path` is relative to `payload/`). |
| `display_files` | list of strings | no | empty | Display files stored alongside `agent-marketplace.yaml`. |
| `content_digest` | string | no | computed | Expected SHA-256 package content digest written by `target pack`. |
| `mapping_digest` | string | no | computed | Expected SHA-256 delivery mapping digest written by `target pack`. |
| `metadata` | mapping | no | empty | Optional `requires` and `manual_setup` entries. |
| `provenance` | mapping | no | empty | Optional provenance metadata. |

## Organization target preapprovals

Administrators may declare exact preapprovals under `target_preapprovals:` in the organization root (`/etc/agent-marketplace/config.yaml` only; forbidden in included fragments and in user, repository, or personal-local files).

```yaml
target_preapprovals:
  - os: linux
    target_id: example-app
    profile_digest: "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
    canonical_root: /home/alice/.config/example-app
    canonical_state_root: /home/alice/.local/state/agent-marketplace
    command_roles: [initial-load]
    executable:
      canonical_path: /usr/bin/example-app
      sha256: "sha256:fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
```

| Field | Type | Required | Description |
|---|---|:---:|---|
| `os` | string | yes | Operating system: `linux` or `macos`. |
| `target_id` | string | yes | Non-compiled target profile ID. |
| `profile_digest` | string | yes | Exact `sha256:<64 lowercase hex>` digest of the profile bytes. |
| `canonical_root` | string | yes | Exact canonical target directory (no wildcards or relative paths). |
| `canonical_state_root` | string | yes | Exact canonical XDG state root. |
| `command_roles` | list of strings | yes | Approved command roles (for example `version_probe`, `initial-load`, `inventory`, `register`, `unregister`), or `[]` when no commands run. |
| `executable` | mapping or `"no-execution"` | yes | Either `{canonical_path, sha256}` binding the host executable, or the string `"no-execution"` when `command_roles` is empty. |

## Related documentation

- [Target profiles explanation](../explanation/target-profiles.md)
- [Command line: `target`](./cli.md#target)
- [Marketplace operator configuration](./marketplace-operator-configuration.md#registriestarget_profile_assessments)
- [How to approve and deploy a place target](../how-to/approve-and-deploy-a-place-target.md)
