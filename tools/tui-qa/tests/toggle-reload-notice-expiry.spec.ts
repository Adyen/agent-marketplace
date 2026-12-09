import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { after, before } from "node:test";

import { defineFixture, locate, step, waitForExit } from "./helpers.js";
import { write } from "./process-helpers.js";

const journey = defineFixture("toggle-reload-notice-expiry", ["tui"]);
before(async () => {
  await journey.setup();
  const fixture = journey.current();
  // Exercise the Git fallback so the wrapper can gate the authoritative reload.
  const snapshots = path.join(fixture.cacheDir, "exact-git", "snapshots");
  const entries = fs.readdirSync(snapshots, { withFileTypes: true }).filter((entry) => entry.isDirectory());
  assert.ok(entries.length > 0, "fixture has no exact snapshot to gate");
  for (const entry of entries) {
    fs.appendFileSync(path.join(snapshots, entry.name, ".git", "config"), "\n# use Git for the reload gate\n");
  }
  const bin = path.join(fixture.root, "bin");
  write(path.join(bin, "git"), `#!/bin/sh
root=$(dirname "$0")/..
case " $* " in
  *" ls-tree "*)
    if [ -f "$root/workspace/.agents/config.local.yaml" ]; then
      i=0
      while [ ! -f "$root/release-reload" ] && [ "$i" -lt 300 ]; do
        sleep 0.1
        i=$((i + 1))
      done
      echo 'injected reload failure' >&2
      exit 1
    fi
    ;;
esac
exec /usr/bin/git "$@"
`, 0o700);
  fixture.env.PATH = `${bin}:${fixture.env.PATH}`;
});
after(journey.cleanup);

journey.test("failed toggle reload notice expires without further input", async (terminal) => {
  const fixture = journey.current();
  const localConfig = path.join(fixture.repo, ".agents", "config.local.yaml");
  const generatedSkill = path.join(fixture.repo, ".factory", "skills", "alpha-skill");
  const releaseReload = path.join(fixture.root, "release-reload");
  let reloadReleased = false;

  try {
    await step("settled fixture baseline", () => {}, async () => {
      await locate(terminal, "alpha-skill").expect();
      await locate(terminal, "~ in sync").unique().expect({ timeout: 30_000 });
    });
    await step("select alpha-skill", () => terminal.write("G"), async () => {
      await locate(terminal, /Name:\s+alpha-skill/).unique().expect();
    });
    await step("open scope toggle", () => terminal.write(" "), async () => {
      await locate(terminal, "Local ✗").unique().expect();
    });
    await step("enable alpha-skill locally", () => terminal.write("l"), async () => {
      await locate(terminal, "Enabled alpha-skill").unique().expect();
    });
    assert.equal(fs.readFileSync(localConfig, "utf8"), fixture.expectedLocalConfig);

    await step("success notice expires while reload remains gated", () => {}, async () => {
      await locate(terminal, "Enabled alpha-skill").expect({ not: true, timeout: 6_000 });
    });
    write(releaseReload, "");
    reloadReleased = true;
    await step("failed authoritative reload shows its notice", () => {}, async () => {
      await locate(terminal, "error: ").unique().expect({ timeout: 15_000 });
      await locate(terminal, /! [1-9][0-9]* errors/).unique().expect();
    });
    await step("failure notice expires without input", () => {}, async () => {
      await locate(terminal, "error: ").expect({ not: true, timeout: 8_000 });
      await locate(terminal, /! [1-9][0-9]* errors/).unique().expect();
      await locate(terminal, "q quit").unique().expect();
    });
    assert.equal(fs.readFileSync(localConfig, "utf8"), fixture.expectedLocalConfig);
    assert.equal(fs.lstatSync(generatedSkill, { throwIfNoEntry: false }), undefined);

    await step("hard quit", () => terminal.write("\x03"), async () => {
      assert.equal((await waitForExit(terminal)).exitCode, 0);
    });
  } finally {
    if (!reloadReleased) write(releaseReload, "");
  }
});
