# Serve your first target package

In this tutorial, you publish a small Herdr App mod from a temporary Git registry, index it in a local Marketplace with `target_profile_assessments`, and read the published package over the Marketplace HTTP API. The registry, database, and blob store stay inside one temporary directory.

## Before you begin

You need Git 2.28 or later, Python 3, `curl`, and `agent-marketplace` on your `PATH`. Ports `8000`, `8080`, and `9090` must be free on `127.0.0.1`.

Confirm the CLI is ready:

```bash
agent-marketplace --version
```

Run every step in the same terminal so `TUTORIAL_ROOT` stays set:

```bash
TUTORIAL_ORIGINAL_DIR=$PWD
TUTORIAL_ROOT=$(mktemp -d)
cd "$TUTORIAL_ROOT"
```

## 1. Create a scratch Git registry

Create a bare repository for the local HTTP server and a working clone for the package:

```bash
git init --bare registry.git
git init -b main registry
git -C registry remote add origin "$TUTORIAL_ROOT/registry.git"
mkdir -p registry/packages/herdr-app/mod/hello/payload registry/skills/catalogue
cat > registry/packages/herdr-app/mod/hello/agent-marketplace.yaml <<'EOF'
target_id: herdr-app
kind: herdr-app/mod
name: hello
files:
  - source_path: guide.md
    destination_path: mods/hello/guide.md
EOF
cat > registry/packages/herdr-app/mod/hello/payload/guide.md <<'EOF'
This mod was indexed by a local Marketplace.
EOF
cat > registry/skills/catalogue/SKILL.md <<'EOF'
---
name: catalogue
description: Catalogued package
license: MIT
---
Catalog entry.
EOF
git -C registry add packages skills
git -C registry -c user.name='Tutorial operator' -c user.email='tutorial@example.invalid' commit -m 'Add the hello mod and a catalogued skill'
git -C registry push -u origin main
git --git-dir="$TUTORIAL_ROOT/registry.git" update-server-info
```

Git prints a root-commit line and pushes `main`. The small `skills/catalogue/SKILL.md` gives the registry root a recognizable Claude layout so ingestion succeeds before package assessment starts.

## 2. Serve the scratch registry over HTTP

The Marketplace clones registries over HTTP(S). Serve the bare repository on loopback port `8000`:

```bash
python3 -m http.server 8000 --bind 127.0.0.1 --directory "$TUTORIAL_ROOT" > "$TUTORIAL_ROOT/git-http.log" 2>&1 &
GIT_HTTP_PID=$!
curl --fail --silent --show-error --retry 30 --retry-connrefused --retry-delay 1 \
  http://127.0.0.1:8000/registry.git/info/refs >/dev/null
```

The `curl` command exits with status `0` once the registry is reachable.

## 3. Configure the local Marketplace

Write `marketplace.yaml` with its own SQLite database, blob directory, and `target_profile_assessments` entry. Because the registry uses the built-in `herdr-app` profile, you do not need to compute a profile digest or add a per-package override:

```bash
cat > marketplace.yaml <<EOF
apiVersion: agent-marketplace.io/marketplace/v1
instance:
  id: target-tutorial
  name: Target package tutorial
  canonical_url: http://127.0.0.1:8080
  browser_base: http://127.0.0.1:8080
listen: 127.0.0.1:8080
operations_listen: 127.0.0.1:9090
storage:
  metadata:
    driver: sqlite
    dsn: $TUTORIAL_ROOT/marketplace.db
  blobs:
    driver: filesystem
    path: $TUTORIAL_ROOT/blobs
acquisition_default: mirror
policy:
  license_undeclared: allow
registries:
  - id: tutorial-registry
    slug: target-packages
    origin: http://127.0.0.1:8000/registry.git
    ref: main
    acquisition: mirror
    roots:
      - path: .
        source_harness: claude
    target_profile_assessments:
      herdr-app: builtin:herdr-app
EOF
```

## 4. Reindex the registry

Run a one-time reindex for the `target-packages` slug:

```bash
agent-marketplace serve reindex target-packages --config marketplace.yaml --debug
```

`--debug` mirrors the log to the terminal. Expected output ends with a line like:

```text
time=... level=INFO msg="reindex complete" registries=1
```

Notice that the Marketplace resolved `builtin:herdr-app` and published an assessment for `herdr-app/mod/hello`.

## 5. Read the published package

Start the API role from the same configuration and wait for `/healthz`:

```bash
agent-marketplace serve --role api --config marketplace.yaml > "$TUTORIAL_ROOT/api.log" 2>&1 &
API_PID=$!
curl --fail --silent --show-error --retry 30 --retry-connrefused --retry-delay 1 http://127.0.0.1:8080/healthz
```

Expected output:

```json
{"status":"ok"}
```

Request the published package with the target-package feature header:

```bash
curl -i -H 'X-Agent-Marketplace-Features: target-profile-place-v1' \
  'http://127.0.0.1:8080/api/v1/resources/target-packages/herdr-app%2Fmod/hello'
```

Expected output starts with `HTTP/1.1 200 OK` and returns a JSON object containing `kind: "herdr-app/mod"`, `name: "hello"`, and a `content_digest`. The `%2F` encodes the slash in the HTTP `kind` path segment.

## 6. Clean up

Stop both local servers and delete the temporary directory:

```bash
kill "$API_PID" "$GIT_HTTP_PID"
cd "$TUTORIAL_ORIGINAL_DIR" && rm -rf "$TUTORIAL_ROOT"
```

## Next steps

Now that you have indexed and served a target package, you can:

- Configure registry-relative profiles, exact digest bindings, and per-package overrides: [Marketplace operator configuration reference](../reference/marketplace-operator-configuration.md#registriestarget_profile_assessments)
- Look up the target profile and curated package schemas: [Target profiles reference](../reference/target-profiles.md)
- Read how target profiles work end to end: [Target profiles explanation](../explanation/target-profiles.md)
