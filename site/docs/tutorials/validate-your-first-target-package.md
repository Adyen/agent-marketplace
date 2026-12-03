# Validate your first target package

Use `target dry-run` to check a local target import or a curated package directory. `target pack` validates an import and writes the curated registry layout without running package code.

## Create and validate a small package

```bash
cd "$(mktemp -d)"
mkdir -p source/mods/hello
cat > profile.yaml <<'EOF'
apiVersion: agent-marketplace.io/target-profile/v1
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
EOF
printf 'export const hello = true;\n' > source/mods/hello/main.js
printf 'Sample package\n' > source/README.md
```

Run the command without `--json` for a terminal summary:

```bash
agent-marketplace target dry-run \
  --profile ./profile.yaml \
  --source ./source \
  --import ./import.yaml
```

Pack the validated source into a curated registry package, then validate that directory directly:

```bash
agent-marketplace target pack \
  --profile ./profile.yaml \
  --source ./source \
  --import ./import.yaml \
  --out ./registry

agent-marketplace target dry-run \
  --profile ./profile.yaml \
  --package ./registry/packages/sample-app/mod/hello
```

The pack command prints `Packed packages/sample-app/mod/hello`. The curated dry-run reports `Status: VALID`, the `sample-app/mod` package and its mapping, and the declared `README.md` display file. The package contains `agent-marketplace.yaml`, `payload/mods/hello/main.js`, and `README.md`; an existing package directory is never overwritten.

For scripts, add `--json` to get the same report as indented JSON with `schema_version: 1`:

```bash
agent-marketplace target dry-run \
  --profile ./profile.yaml \
  --source ./source \
  --import ./import.yaml \
  --json
```

Change the manifest to refer to a missing source file, then run the default command:

```bash
sed 's/main.js/missing.js/' import.yaml > refused.yaml
if agent-marketplace target dry-run \
  --profile ./profile.yaml \
  --source ./source \
  --import ./refused.yaml; then
  echo "Expected the invalid package to be refused." >&2
  exit 1
fi
```

The command prints `Status: REFUSED`, includes a stable diagnostic with the source path, and exits nonzero. Use the same `--json` flag when a script needs to handle the refused report.
