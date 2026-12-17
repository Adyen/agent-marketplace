# Adapters reference

This page specifies the file formats used by adapters, local import manifests, curated registry resources, and organization adapter pretrusts.

## Name grammar

Adapter and resource identifiers follow strict ASCII rules:

| Identifier | Pattern | Length |
|---|---|---|
| `adapter_id` | `^[a-z][a-z0-9-]*$` | 1 to 64 bytes |
| `<local-kind>` | `^[a-z][a-z0-9-]*$` | 1 to 64 bytes |
| `name` | `^[a-z0-9][a-z0-9._-]*$` | 1 to 128 bytes |

- In profile sidecars, import manifests, and Marketplace HTTP routes, a scoped package kind uses a slash: `<target_id>/<local-kind>` (for example `herdr-app/mod`).
- In consumer v4 configuration locators and CLI arguments (such as `resource verify`), a scoped package kind uses a dot: `<target_id>.<local-kind>` (for example `herdr-app.mod/night-light`).

## Adapter (`adapter/v1`)

An adapter is a single strict YAML mapping document (maximum 4 MiB). Unknown fields, duplicate keys, aliases, and merge keys are rejected. In a Git or local-directory registry, place adapters at `adapters/<adapter-id>.yaml`.

### Minimal example

```yaml
apiVersion: agent-marketplace.io/adapter/v1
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
| `apiVersion` | string | yes | none | Must equal `agent-marketplace.io/adapter/v1`. |
| `id` | string | yes | none | Target identifier (`adapter_id`). Must not collide with a compiled harness ID. |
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
| `verify` | string | no | none | Key from top-level `checks` used for post-placement and `resource verify` checks. |
| `identity` | mapping | `register` only | none | `{file, format, field}` locating the package registration ID (`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`). |
| `register` | list of strings | `register` only | none | Literal argv passed to `host.executable` to register a package. Must contain `{path}` as a standalone argument. |
| `unregister` | list of strings | `register` only | none | Literal argv passed to `host.executable` to remove a registration. Must contain `{id}` as a standalone argument. |
| `inventory` | mapping | `register` only | none | `{command, items, id, path}` querying live registrations from `host.executable`. |
| `ingest` | list of ingest rules | no | empty | Declarative native source discovery rules for `deliver: place` kinds. See [`kinds.<local-kind>.ingest[]`](#kindslocal-kindingest). |

### `kinds.<local-kind>.ingest[]`

Optional per-kind rules that let an explicitly selected adapter discover native resources directly inside a source layout, so authors do not have to commit a second curated copy. Rules are data only: discovery never executes repository or adapter commands, never modifies the source, and never grants destinations beyond `into`, `support_files`, and `aggregates`. Sources opt in explicitly through `source_adapter` in consumer configuration or on a mirrored registry root; adapters without `ingest` rules and curated `resources/` packages keep working unchanged.

Each rule matches a marker file and maps the marker's directory into one package through the same validation as an import manifest: package limits, shipped-name restrictions, fragment checks, and destination policy all still apply. Marker discovery visits at most 100,000 directory entries and each discovered package is limited to 64 files.

| Field | Type | Required | Description |
|---|---|:---:|---|
| `marker` | string | yes | Source-relative marker path whose final component is a literal filename (for example `mods/*/mod.json`). Components are literal names or the `*` wildcard, and `*` is not allowed as the final component. At most 12 components; markers must be unique per kind. |
| `name` | string | yes | `directory`: the resource name is the marker's parent directory (the marker must sit below the root). `manifest`: the name is read from the marker file's JSON `name` field. |
| `into` | string | yes | Destination prefix containing exactly one `{name}` path segment and a trailing `/`; `{name}` expands to the resource name. |
| `metadata` | string | no | Single filename (no `/`) for JSON `name` and same-kind `requires`. A positive `owner_up` requires this declaration. The loader uses the ancestor's `requires` only when its `name` exactly matches the resource name. |
| `owner_up` | integer | no | Number of directories to climb from the marker's parent to find the owner. At `0`, the package is its own owner. For a positive value, missing metadata or a different `name` leaves the package without the ancestor's dependencies, metadata, display files or fragments. For example, a plugin named `collection` does not supply `keys.json` to its `widget` mod. |
| `display` | list of strings | no | Source-relative files preserved for display and not installed. |
| `exclude` | list of strings | no | Source-relative files or directories skipped during the package walk. `.git` is always skipped. |
| `exclude_names` | list of strings | no | Case-sensitive basenames to skip during marker discovery and the package walk. A matching directory skips its whole subtree. Use a literal basename or one leading or trailing `*` with a nonempty literal, such as `"*.d.ts"`, `"test_*"` or `".*"`. No path separators or other glob syntax. Exclusions cannot hide literal marker components, required files, explicit mappings, metadata, display files or fragments. |
| `required` | list of strings | no | Source-relative files that must exist. |
| `files` | list of `{source_path, destination_path}` | no | Explicit destination overrides for individual source files; every listed file must exist. |
| `fragments` | map of aggregate name to source path | no | Source files producing fragment entries for an aggregate the kind declares. |

Discovery refuses duplicate `(kind, name)` coordinates, conflicting file or aggregate ownership, symlinks in selected payloads, missing required or mapped files, shipped names and exceeded limits. It reports the affected path and does not install or publish a partial result.

## Built-in `herdr-app` adapter

The CLI and Marketplace ship one built-in adapter, referenced as `herdr-app` or `builtin:herdr-app`. Inspect its exact bytes and digest offline with `agent-marketplace adapter show herdr-app`.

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
| Native discovery (`mod` ingest) | `mod.json` (standalone), `mods/*/mod.json` (native mods directory), `plugins/*/*/mods/*/mod.json` (owner-grouped plugin collections); metadata `plugin.json`, `keys.json` fragments into `keys`, `README.md`, `RECIPE.md` and `preview.png` for display only; `skills`/`.agents` excluded |
| Shipped names | `mod`: `built-in-manager`; `layout`: `default` |

Native Herdr mod imports skip `test_*`, `*.d.ts`, `jsconfig.json`, `__pycache__`, `node_modules` and `.DS_Store` at every depth. A runtime import of a missing helper still fails validation. Older adapter readers that do not recognize `exclude_names` must be updated before loading rules that use it.

For a matching plugin owner, setup notes flag a separate same-name support directory and, when no dependencies are declared, separately selectable sibling mods. Review the plugin's setup instructions: these notes do not install siblings or copy files outside `mods/`. The initial-load check does not test features that call external helpers.

## Resource import manifest (`resource-import/v1`)

Used by `agent-marketplace resource validate` and `agent-marketplace resource pack` to validate local source files before curation. The manifest is a single strict YAML mapping (maximum 1 MiB).

```yaml
apiVersion: agent-marketplace.io/resource-import/v1
adapter_id: sample-app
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
| `apiVersion` | string | yes | none | Must equal `agent-marketplace.io/resource-import/v1`. |
| `adapter_id` | string | yes | none | Must match the profile `id`. |
| `kind` | string | yes | none | Structured kind `<target_id>/<local-kind>`. |
| `name` | string | yes | none | Package name. Must not match `host.shipped[<local-kind>]`. |
| `mappings` | list of `{source_path, destination_path}` | conditional | empty | Required unless the kind has no `into` directories, declares `aggregates`, and `fragments` is non-empty. Paths are slash-separated relative paths with no `..` segments or symlinks. |
| `fragments` | list of `{aggregate, source_path}` | no | empty | JSON aggregate fragments bound to an aggregate declared on the kind. |
| `display_files` | list of strings | no | empty | Non-installed source files (such as `README.md`) preserved for display and reported as excluded with reason `display`. |
| `metadata` | mapping | no | empty | Optional `requires` (prerequisite entries) and `manual_setup` (list of human setup notes). |

## Curated registry resource layout

Curated packages in a Git or local-directory registry live at:

```text
resources/<target-id>/<local-kind>/<name>/
├── agent-marketplace.yaml
├── payload/
│   └── <mapped files and aggregate fragments>
└── <optional display_files>
```

`agent-marketplace resource pack` generates this directory and its `agent-marketplace.yaml` sidecar directly from a validated import manifest.

### Sidecar fields (`agent-marketplace.yaml`)

| Field | Type | Required | Default | Description |
|---|---|:---:|---|---|
| `adapter_id` | string | yes | none | Target identifier matching `<target-id>` in the directory path. |
| `kind` | string | yes | none | Structured kind `<target-id>/<local-kind>` matching the directory path. |
| `name` | string | yes | none | Package name matching `<name>` in the directory path. |
| `files` | list of `{source_path, destination_path}` | conditional | empty | Payload files (`source_path` is relative to `payload/`). Required unless the kind is fragment-only and `fragments` is non-empty. |
| `fragments` | list of `{aggregate, source_path}` | no | empty | Aggregate fragment files (`source_path` is relative to `payload/`). |
| `display_files` | list of strings | no | empty | Display files stored alongside `agent-marketplace.yaml`. |
| `content_digest` | string | no | computed | Expected SHA-256 package content digest written by `resource pack`. |
| `mapping_digest` | string | no | computed | Expected SHA-256 delivery mapping digest written by `resource pack`. |
| `metadata` | mapping | no | empty | Optional `requires` and `manual_setup` entries. |
| `provenance` | mapping | no | empty | Optional provenance metadata. |

## Organization adapter pretrusts

Administrators may declare exact preapprovals under `adapter_pretrusts:` in the organization root (`/etc/agent-marketplace/config.yaml` only; forbidden in included fragments and in user, repository, or personal-local files).

```yaml
adapter_pretrusts:
  - os: linux
    adapter_id: example-app
    adapter_digest: "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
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
| `adapter_id` | string | yes | Non-compiled adapter ID. |
| `adapter_digest` | string | yes | Exact `sha256:<64 lowercase hex>` digest of the profile bytes. |
| `canonical_root` | string | yes | Exact canonical target directory (no wildcards or relative paths). |
| `canonical_state_root` | string | yes | Exact canonical XDG state root. |
| `command_roles` | list of strings | yes | Approved command roles (for example `version_probe`, `initial-load`, `inventory`, `register`, `unregister`), or `[]` when no commands run. |
| `executable` | mapping or `"no-execution"` | yes | Either `{canonical_path, sha256}` binding the host executable, or the string `"no-execution"` when `command_roles` is empty. |

## Related documentation

- [Adapters explanation](../explanation/adapters.md)
- [Command line: `adapter`](./cli.md#adapter) · [`resource`](./cli.md#resource)
- [Marketplace operator configuration](./marketplace-operator-configuration.md#registriesadapter_assessments)
- [How to approve and deploy an adapter](../how-to/approve-and-deploy-an-adapter.md)
