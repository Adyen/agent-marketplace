# Validate your first resource package

In this tutorial, you validate a local resource package with `resource validate`, preview placement against a destination folder, pack the package into a curated registry layout with `resource pack`, and confirm how a broken manifest is refused. Everything runs inside one temporary folder, so nothing in your real setup changes.

## Before you begin

You need `agent-marketplace` on your `PATH`, on macOS or Linux. See [Install](../install.md).

Check that the CLI is ready:

```bash
agent-marketplace --version
```

## 1. Create a temporary workspace and sample package

Create a temporary folder and move into it:

```bash
TUTORIAL_DIR=$(mktemp -d)
cd "$TUTORIAL_DIR"
```

Create a minimal target profile (`profile.yaml`), a local import manifest (`import.yaml`), and two source files:

```bash
mkdir -p source/mods/hello
cat > profile.yaml <<'EOF'
apiVersion: agent-marketplace.io/adapter/v1
id: sample-app
label: Sample App
platforms: [macos, linux]
roots:
  user:
    override: SAMPLE_APP_HOME
    default:
      macos: {base: home, path: .config/sample-app}
      linux: {base: home, path: .config/sample-app}
    allowed_bases: [home]
kinds:
  mod: {deliver: place, into: [mods/]}
EOF
cat > import.yaml <<'EOF'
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
EOF
printf 'export const hello = true;\n' > source/mods/hello/main.js
printf 'Sample package\n' > source/README.md
```

Notice that `source/` has no Agent Marketplace metadata inside it. The external `import.yaml` manifest declares which files belong to the package and where they go.

## 2. Validate the local import

Run `resource validate` to validate `import.yaml` and `source/` against `profile.yaml`:

```bash
agent-marketplace resource validate \
  --adapter ./profile.yaml \
  --source ./source \
  --import ./import.yaml
```

Expected output:

```text
Status: VALID
Profile: "sample-app"
Profile revision: "sha256:1253bb0b32c16eef8853cc83fe80daef0885530cfd16ff997b622e2b20a13885"
Package: "sample-app" ("sample-app/mod", "hello")
Mappings (1):
  "mods/hello/main.js" -> "mods/hello/main.js"
Fragments: none
Excluded files (1):
  "README.md" ("display")
Requirements: none
Manual setup (1):
  "pending": "Review the app settings after import."
Destination check: NOT REQUESTED
Destination claims: none
Destination conflicts: none
Diagnostics: none
```

Notice that `Status` is `VALID`, `Mappings (1)` lists `mods/hello/main.js`, and `Excluded files (1)` separates `README.md` as a display file rather than reporting it as a diagnostic.

## 3. Preview placement against a destination folder

Create an empty directory and pass its absolute path to `--destination`:

```bash
mkdir -p dest
agent-marketplace resource validate \
  --adapter ./profile.yaml \
  --source ./source \
  --import ./import.yaml \
  --destination "$PWD/dest"
```

Expected output includes:

```text
Destination check: CHECKED
Destination claims (1):
  "mods/hello/main.js" ("claim")
Destination conflicts: none
Diagnostics: none
```

Notice that `--destination` checks local directories even outside the profile's `allowed_bases` (`home`) and never writes any files into `$PWD/dest`.

## 4. Pack the package and validate the curated directory

Write the curated registry layout with `resource pack`, then validate the packed directory directly with `--resource`:

```bash
agent-marketplace resource pack \
  --adapter ./profile.yaml \
  --source ./source \
  --import ./import.yaml \
  --out ./registry

agent-marketplace resource validate \
  --adapter ./profile.yaml \
  --resource ./registry/packages/sample-app/mod/hello
```

Expected output from `resource pack`:

```text
Packed packages/sample-app/mod/hello
```

Expected output from `resource validate --package`:

```text
Status: VALID
Profile: "sample-app"
Profile revision: "sha256:1253bb0b32c16eef8853cc83fe80daef0885530cfd16ff997b622e2b20a13885"
Package: "sample-app" ("sample-app/mod", "hello")
Mappings (1):
  "mods/hello/main.js" -> "mods/hello/main.js"
Fragments: none
Excluded files (1):
  "README.md" ("display")
Requirements: none
Manual setup (1):
  "pending": "Review the app settings after import."
Destination check: NOT REQUESTED
Destination claims: none
Destination conflicts: none
Diagnostics: none
```

Notice that `resource pack` generated `agent-marketplace.yaml`, copied `payload/mods/hello/main.js` byte-for-byte, and preserved `README.md`. An existing package directory is never overwritten.

For scripts, add `--json` to any `resource validate` call to print the same report as indented JSON with `schema_version: 1`.

## 5. Confirm that a broken manifest is refused

Point the manifest at a missing file and run `resource validate` again:

```bash
sed 's/main.js/missing.js/' import.yaml > refused.yaml
agent-marketplace resource validate \
  --adapter ./profile.yaml \
  --source ./source \
  --import ./refused.yaml
```

The command exits with status `1` and prints:

```text
Status: REFUSED
...
Diagnostics (1):
  "target.import.mapped-file-invalid" at "mods/hello/missing.js": "target.import.mapped-file-invalid: mods/hello/missing.js: package \"sample-app/mod/hello\": open leaf .../source/mods/hello/missing.js: file does not exist"
Error: target.import.mapped-file-invalid
```

Notice the stable diagnostic code (`target.import.mapped-file-invalid`) and the offending source path.

## 6. Clean up

Leave the temporary folder and delete it:

```bash
cd ~
rm -rf "$TUTORIAL_DIR"
```

## Next steps

Now that you have validated and packed a resource package, you can:

- Index and serve a curated package from a local Marketplace: [Tutorial: serve your first resource package](./serve-your-first-target-package.md)
- Deploy and verify a resource package as a consumer: [Tutorial: deploy your first resource package](./deploy-your-first-target-package.md)
- Look up every profile, import manifest, and sidecar field: [Target profiles reference](../reference/target-profiles.md)
- Read every `resource validate` and `resource pack` flag: [Command line: `target`](../reference/cli.md#target)
