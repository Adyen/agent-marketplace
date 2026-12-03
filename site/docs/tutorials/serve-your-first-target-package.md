# Serve your first target package

In this tutorial, you will publish a small Herdr App mod from a temporary Git registry and read it from a separate local Marketplace. The registry, Marketplace database, and blob store stay under one temporary directory.

## Before you begin

You need Git 2.28 or later, Python 3, `curl`, and an `agent-marketplace` build with target-package support. Ports `8000`, `8080`, and `9090` must be free.

Check the CLI:

```bash
agent-marketplace --version
```

Run every step in the same terminal so the `TUTORIAL_ROOT` variable stays set:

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

Git prints a root-commit line for the commit. The package sidecar names the target, kind, package, and file mapping. The small `skills/catalogue/SKILL.md` gives the registry root a recognizable Claude layout; an ingestion root with no recognizable harness layout fails the reindex before package assessment starts.

## 2. Serve the scratch registry over HTTP

The Marketplace accepts HTTP(S) registry URLs. Publish the bare repository's Git metadata to a loopback-only static server:

```bash
python3 -m http.server 8000 --bind 127.0.0.1 --directory "$TUTORIAL_ROOT" > "$TUTORIAL_ROOT/git-http.log" 2>&1 &
GIT_HTTP_PID=$!
curl --fail --silent --show-error --retry 30 --retry-connrefused --retry-delay 1 \
  http://127.0.0.1:8000/registry.git/info/refs >/dev/null
```

The `curl` command exits with status 0 when the registry is reachable.

## 3. Configure a separate Marketplace instance

Write an operator configuration with its own database and blob directory. The registry uses a built-in profile, so no profile digest or package-level override is needed.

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

Run a one-time reindex for the configured registry slug:

```bash
agent-marketplace serve reindex target-packages --config marketplace.yaml --debug
```

The `--debug` flag mirrors the log to the terminal (by default it goes to the log file under `~/.agent-marketplace/logs/`). The output includes a line like:

```text
time=... level=INFO msg="reindex complete" registries=1
```

The Marketplace resolves the built-in Herdr App profile and publishes an assessment for `herdr-app/mod/hello`.

## 5. Read the published package

Start the API role from the same configuration and wait for its health endpoint:

```bash
agent-marketplace serve --role api --config marketplace.yaml > "$TUTORIAL_ROOT/api.log" 2>&1 &
API_PID=$!
curl --fail --silent --show-error --retry 30 --retry-connrefused --retry-delay 1 http://127.0.0.1:8080/healthz
```

The health check returns `{"status":"ok"}`. Request the package with the target-package feature header:

```bash
curl -i -H 'X-Agent-Marketplace-Features: target-profile-place-v1' \
  'http://127.0.0.1:8080/api/v1/resources/target-packages/herdr-app%2Fmod/hello'
```

Expect `HTTP/1.1 200 OK` and a JSON response with a `content_digest`. The `%2F` encodes the slash in the HTTP `kind` path segment.

Stop the two local servers and remove the scratch files:

```bash
kill "$API_PID" "$GIT_HTTP_PID"
cd "$TUTORIAL_ORIGINAL_DIR" && rm -rf "$TUTORIAL_ROOT"
```

## Next steps

See the [Marketplace operator configuration reference](../reference/marketplace-operator-configuration.md) for registry-relative profiles, exact digest binding, and per-package overrides.
