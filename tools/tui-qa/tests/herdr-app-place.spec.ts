import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { after, before, beforeEach } from "node:test";
import process from "node:process";

import { defineFixture, locate, step, waitForExit } from "./helpers.js";
import type { Fixture } from "./fixture.js";
import { createMarketplaceStub, type MarketplaceStub } from "./marketplace-stub.js";
import { runAM } from "./process-helpers.js";

const journey = defineFixture("herdr-app-place", ["tui"], 80, 24);
let marketplaceStub: MarketplaceStub | undefined;
let journeyCount = 0;

const seedPlaceFixture = (fixture: Fixture): void => {
  if (!marketplaceStub) throw new Error("adapter Marketplace stub is unavailable");
  const repositoryRoot = process.env.AM_TUI_QA_REPO_ROOT;
  if (!repositoryRoot) throw new Error("repository root is unavailable");
  const { GOMODCACHE, GOCACHE } = JSON.parse(execFileSync(
    "go",
    ["env", "-json", "GOMODCACHE", "GOCACHE"],
    { encoding: "utf8" },
  )) as { GOMODCACHE: string; GOCACHE: string };
  const stateRoot = fs.realpathSync(fixture.stateDir);
  const marketplaceCacheRoot = path.join(fixture.cacheDir, "marketplace");
  fs.mkdirSync(marketplaceCacheRoot, { recursive: true });
  const cacheRoot = fs.realpathSync(marketplaceCacheRoot);
  execFileSync("go", [
    "run", "./tools/tui-qa/place_fixture.go", fixture.root, fixture.home, stateRoot,
    fixture.env.HERDR_APP_HOME!, cacheRoot,
    marketplaceStub.url, marketplaceStub.instanceID, marketplaceStub.registryID, marketplaceStub.registrySlug,
  ], {
    cwd: repositoryRoot,
    env: {
      ...process.env,
      HOME: fixture.env.HOME,
      XDG_CONFIG_HOME: fixture.env.XDG_CONFIG_HOME,
      XDG_STATE_HOME: fixture.env.XDG_STATE_HOME,
      HERDR_APP_HOME: fixture.env.HERDR_APP_HOME,
      GOMODCACHE,
      GOCACHE,
      GOPROXY: "off",
      CGO_ENABLED: "0",
    },
    encoding: "utf8",
    timeout: 90_000,
  });
};

before(async () => {
  await journey.setup();
  marketplaceStub = await createMarketplaceStub({
    placeDataDir: path.join(journey.current().root, "marketplace-stub-place"),
  });
  const fixture = journey.current();
  const marketplaceCacheRoot = path.join(fixture.cacheDir, "marketplace");
  for (const directory of [fixture.env.XDG_CONFIG_HOME, fixture.env.XDG_STATE_HOME, fixture.stateDir, marketplaceCacheRoot]) {
    fs.mkdirSync(directory, { recursive: true });
  }
  const home = fs.realpathSync(fixture.home);
  const xdgConfigHome = fs.realpathSync(fixture.env.XDG_CONFIG_HOME);
  const xdgStateHome = fs.realpathSync(fixture.env.XDG_STATE_HOME);
  const requestedRoot = path.join(home, "herdr-app");
  fs.mkdirSync(requestedRoot, { recursive: true });
  const targetRoot = fs.realpathSync(requestedRoot);
  const bin = path.join(fixture.root, "bin");
  fixture.env.HOME = home;
  fixture.env.XDG_CONFIG_HOME = xdgConfigHome;
  fixture.env.XDG_STATE_HOME = xdgStateHome;
  fixture.env.HERDR_APP_HOME = targetRoot;
  fixture.env.PATH = `${bin}${path.delimiter}${fixture.env.PATH}`;
  const organizationConfigPath = path.join(fixture.root, "etc", "agent-marketplace", "config.yaml");
  fs.mkdirSync(path.dirname(organizationConfigPath), { recursive: true });
  fs.writeFileSync(organizationConfigPath, "apiVersion: agent-marketplace/v4\n");
  fixture.env.AGENT_MARKETPLACE_V3_ORG_CONFIG = organizationConfigPath;
  seedPlaceFixture(fixture);
});
beforeEach(async () => {
  if (journeyCount++ === 0) return;
  const fixture = journey.current();
  fixture.resetPersonalState();
  for (const target of ["herdr-app", "pending-app", "broken-app"]) {
    fs.rmSync(path.join(fixture.home, target), { recursive: true, force: true });
  }
  fs.rmSync(path.join(fixture.root, "review-source"), { recursive: true, force: true });
  fs.rmSync(fixture.cacheDir, { recursive: true, force: true });
  fs.mkdirSync(fixture.stateDir, { recursive: true });
  fs.mkdirSync(fixture.cacheDir, { recursive: true });
  seedPlaceFixture(fixture);
  fs.rmSync(path.join(fixture.env.HERDR_APP_HOME!, "mods", "review-reload"), { recursive: true, force: true });
  fs.writeFileSync(fixture.env.AGENT_MARKETPLACE_V3_ORG_CONFIG!, "apiVersion: agent-marketplace/v4\n");
  const userConfigPath = path.join(fixture.home, ".agents", "config.yaml");
  fs.mkdirSync(path.dirname(userConfigPath), { recursive: true });
  fs.writeFileSync(userConfigPath, `apiVersion: agent-marketplace/v4
harnesses: [factory]
`);
  fs.writeFileSync(path.join(fixture.home, ".agents", "lock.yaml"),
    "apiVersion: agent-marketplace-lock/v2\nscope: user\n");
  const synced = await runAM(fixture, ["sync"]);
  if (synced.status !== 0) throw new Error(`reset fixture sync failed: ${synced.stderr || synced.stdout}`);
});
after(() => {
  marketplaceStub?.close();
  journey.cleanup();
});

// spec: target-profile-place/tui-guides-herdr-target-selection-approval-status-and-collision-remediation
// spec: target-profile-place/missing-direct-package-preserves-unrelated-collision-guidance
// spec: target-profile-place/direct-aggregate-fragments-are-not-whole-file-collisions
// spec: tui-navigation/adapters-subgroup-resources-per-adapter-with-independent-folding-and-search
// spec: tui-navigation/harness-modal-preserves-adapters-and-adapter-rows-report-accurate-kind-drift-search-and-toggle-guards
// spec: tui-navigation/full-width-adapter-detail-drift-triggered-sync-and-trust-remediation-in-tui
journey.test("selected Herdr targets and package evidence are visible", async (terminal) => {
  await step("settled fixture baseline", () => {}, async () => {
    await locate(terminal, "beta-skill").expect({ timeout: 30_000 });
    await locate(terminal, /~ \d+ out of sync/).unique().expect();
  });
  await step("pending profile skips its uncached package archive", () => terminal.write("e"), async () => {
    await locate(terminal, /Warnings \(\d+\)/).unique().expect();
    await locate(terminal, /agent-marketplace\s+adapter\s+trust\s+pending-app\s+--\s*enable/).expect();
    const screen = await terminal.text();
    assert.doesNotMatch(screen, /pending-helper|place-archive-missing/);
  });
  await step("return from baseline warnings", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Adapters").unique().expect();
  });
  const fixture = journey.current();
  const organizationConfigPath = fixture.env.AGENT_MARKETPLACE_V3_ORG_CONFIG!;
  const organizationBaseline = fs.readFileSync(organizationConfigPath);
  const scanWarningFrames = async (inspect: (frame: string) => void) => {
    await locate(terminal, "esc/e close").unique().expect();
    terminal.write("g");
    await locate(terminal, /Warnings \(\d+\)/).unique().expect();
    const deadline = Date.now() + 30_000;
    let frame = (await terminal.text()).replace(/\s+/g, " ");
    while (true) {
      inspect(frame);
      if (frame.includes("Press esc to close")) {
        terminal.write("g");
        await locate(terminal, /Warnings \(\d+\)/).unique().expect();
        return;
      }
      const previous = frame;
      terminal.write("\x04");
      while (Date.now() < deadline) {
        await new Promise((resolve) => setTimeout(resolve, 50));
        frame = (await terminal.text()).replace(/\s+/g, " ");
        if (frame !== previous) break;
      }
      assert.notEqual(frame, previous, "Ctrl-D must advance to an overlapping warning frame before the bounded deadline");
    }
  };
  const pendingAppDigest = fs.readFileSync(path.join(fixture.home, ".agents", "lock.yaml"), "utf8").match(
    /kind: adapter\n\s+name: pending-app\n[\s\S]*?revision_digest: (sha256:[0-9a-f]{64})/,
  )?.[1];
  assert.ok(pendingAppDigest, "fixture lock must pin the pending-app adapter identity digest");
  const writeOrganizationPretrust = (adapter: string, digest: string, root: string) => {
    fs.writeFileSync(organizationConfigPath, `apiVersion: agent-marketplace/v4
adapter_pretrusts:
  - os: ${JSON.stringify(process.platform === "darwin" ? "macos" : "linux")}
    adapter_id: ${JSON.stringify(adapter)}
    adapter_digest: ${JSON.stringify(digest)}
    canonical_root: ${JSON.stringify(fs.realpathSync(root))}
    canonical_state_root: ${JSON.stringify(fs.realpathSync(fixture.stateDir))}
    executable: no-execution
`);
  };
  writeOrganizationPretrust("pending-app", pendingAppDigest, path.join(fixture.env.HOME!, "pending-app"));
  await step("reload with exact organization pretrust for pending-app", () => terminal.write("r"), async () => {
    await locate(terminal, "Reloaded").unique().expect({ timeout: 30_000 });
    await locate(terminal, "~ drift unavailable").unique().expect();
  });
  await step("organization-preapproved adapter advises no trust command", () => terminal.write("e"), async () => {
    let sawArchiveControl = false;
    await scanWarningFrames((frame) => {
      assert.doesNotMatch(frame, /agent-marketplace adapter trust pending-app --\s*enable/,
        "an organization-preapproved adapter must not advise a local trust command");
      sawArchiveControl ||= frame.includes("place-archive-missing");
    });
    assert.equal(sawArchiveControl, true,
      "the admitted pending-app archive complaint must appear somewhere in the warnings");
  });
  await step("close pretrust warnings", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Adapters").unique().expect();
  });
  fs.writeFileSync(organizationConfigPath, organizationBaseline);
  await step("reload the restored organization config", () => terminal.write("r"), async () => {
    await locate(terminal, "Reloaded").unique().expect({ timeout: 30_000 });
    await locate(terminal, /~ \d+ out of sync/).unique().expect();
  });
  const acquisitionRequests = marketplaceStub?.acquisitionDataRequestCount() ?? 0;
  const collisionPath = path.join(fixture.env.HERDR_APP_HOME!, "mods", "queue-board", "main.js");
  const unmanaged = fs.readFileSync(collisionPath);
  await step("selected place target and package states appear in per-adapter subgroups", () => {}, async () => {
    await locate(terminal, /Adapters\s+\(13\)/).unique().expect();
    await locate(terminal, /▼ herdr-app\s+\(11\)/).unique().expect();
    await locate(terminal, "Adapter herdr-app").unique().expect();
    await locate(terminal, "pane-switcher").expect();
    await locate(terminal, "passed").expect();
    await locate(terminal, /manual\s+setup\s+pending/).expect();
    await locate(terminal, "workspace-bundle").expect();
    await locate(terminal, /unmet\s+prerequisite/).expect();
  });
  await step("fold herdr-app subgroup while sibling pending-app stays expanded", () => terminal.write("jjjjj\r"), async () => {
    await locate(terminal, /▶ herdr-app\s+\(11\)/).unique().expect();
    await locate(terminal, "pane-switcher").expect({ not: true });
    await locate(terminal, /▼ pending-app\s+\(2\)/).unique().expect();
    await locate(terminal, "Adapter pending-app").unique().expect();
  });
  await step("unfold herdr-app subgroup and scroll to remaining herdr-app resources", () => terminal.write("\rjjjjjj"), async () => {
    await locate(terminal, /▼ herdr-app\s+\(11\)/).unique().expect();
    await locate(terminal, "midnight-theme").expect();
    await locate(terminal, "not-configured").expect();
    await locate(terminal, "unowned").expect();
  });
  await step("open pending target search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter for pending target", () => terminal.write("pending-app"), async () => {
    await locate(terminal, "/ pending-app").unique().expect();
  });
  await step("apply pending target filter", () => terminal.write("\r"), async () => {
    await locate(terminal, "Adapter pending-app").unique().expect();
    await locate(terminal, "pending-trust").expect();
  });
  await step("inspect pending target root", () => terminal.write("\r"), async () => {
    await locate(terminal, "adapter: pending-app").unique().expect();
    await locate(terminal, "trust: pending-trust").unique().expect();
    await locate(terminal, /home\/pending-\s*app/).unique().expect();
    await locate(terminal, "esc/q back").unique().expect();
    await locate(terminal, /No bundle tree available/).expect({ not: true });
  });
  await step("return to Place target list", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Adapters").unique().expect();
  });
  await step("clear pending target filter", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "/ pending-app").expect({ not: true });
  });
  assert.equal(marketplaceStub?.acquisitionDataRequestCount() ?? 0, acquisitionRequests,
    "cached pending profile inspection must not request Marketplace data");
  await step("harness modal shows the selected place target", () => terminal.write("H"), async () => {
    await locate(terminal, /Adapters: herdr-app, pending-app/).unique().expect();
  });
  await step("saving harness modal preserves configured adapter IDs", async () => {
    await terminal.write("\r");
    await locate(terminal, "Target harnesses").expect({ not: true });
    await terminal.write("g");
  }, async () => {
    await locate(terminal, /▼ herdr-app\s+\(11\)/).unique().expect();
    const userCfg = fs.readFileSync(path.join(fixture.home, ".agents", "config.yaml"), "utf8");
    assert.match(userCfg, /herdr-app/, "saving harness modal must preserve herdr-app in config");
    assert.match(userCfg, /pending-app/, "saving harness modal must preserve pending-app in config");
  });
  await step("open search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter for the approved target", () => terminal.write("trusted"), async () => {
    await locate(terminal, "/ trusted").unique().expect();
    await locate(terminal, "Adapter herdr-app").unique().expect();
  });
  await step("apply the target filter", () => terminal.write("\r"), async () => {
    await locate(terminal, /\/ trusted\s+1 match\b/).unique().expect();
    await locate(terminal, /Adapters\s+\(1\)/).unique().expect();
    await locate(terminal, "Adapter herdr-app").unique().expect();
    await locate(terminal, /Kind:\s+adapter/).unique().expect();
    await locate(terminal, "space = toggle").expect({ not: true });
  });
  await step("space on adapter row toasts without opening toggle modal", () => terminal.write(" "), async () => {
    await locate(terminal, "manage adapters with agent-marketplace adapter").unique().expect();
    await locate(terminal, "toggle global").expect({ not: true });
  });
  await step("open the target detail", () => terminal.write("\r"), async () => {
    await locate(terminal, "adapter: herdr-app").unique().expect();
    await locate(terminal, "trust: trusted").unique().expect();
    await locate(terminal, "canonical root:").unique().expect();
    await locate(terminal, /home\/herdr-\s*app/).unique().expect();
    await locate(terminal, "installation:").unique().expect();
    await locate(terminal, "esc/q back").unique().expect();
    await locate(terminal, /No bundle tree available/).expect({ not: true });
  });
  await step("return to the package list", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Adapters").unique().expect();
  });
  await step("clear the target filter", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "/ trusted").expect({ not: true });
  });
  await step("open mod search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter for the verified mod", () => terminal.write("pane-switcher"), async () => {
    await locate(terminal, "/ pane-switcher").unique().expect();
    await locate(terminal, "pane-switcher").expect();
  });
  await step("apply the mod filter", () => terminal.write("\r"), async () => {
    await locate(terminal, /Adapters\s+\(2\)/).unique().expect();
    await locate(terminal, /▼ herdr-app\s+\(2\)/).unique().expect();
    await locate(terminal, /pending-app/).expect({ not: true });
    await locate(terminal, /mod\s+pane-switcher/).expect();
    await locate(terminal, "pane-switcher").expect();
    await locate(terminal, "passed").expect();
    await locate(terminal, /manual\s+setup\s+pending/).expect();
  });
  await step("select the configured adapter resource row", () => terminal.write("j"), async () => {
    await locate(terminal, "selected adapter resource").unique().expect();
    await locate(terminal, "space = toggle").expect();
  });
  await step("adapter resource opens only the user-scope toggle", () => terminal.write(" "), async () => {
    await locate(terminal, "toggle global").unique().expect();
    await locate(terminal, "toggle project").expect({ not: true });
    await locate(terminal, "toggle local").expect({ not: true });
  });
  await step("cancel the adapter resource toggle", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "toggle global").expect({ not: true });
    await locate(terminal, "selected adapter resource").unique().expect();
  });
  await step("return to the read-only status row", () => terminal.write("k"), async () => {
    await locate(terminal, "selected adapter resource").expect({ not: true });
    await locate(terminal, /manual\s+setup\s+pending/).expect();
  });
  await step("inspect the verified mod", () => terminal.write("\r"), async () => {
    await locate(terminal, "initial-load").unique().expect();
    await locate(terminal, "eager-package-load").unique().expect();
    await locate(terminal, "passed").unique().expect();
    await locate(terminal, "pending manual setup").unique().expect();
    await locate(terminal, "runtime evidence: not exercised").unique().expect();
    await locate(terminal, "esc/q back").unique().expect();
  });
  await step("return to the mod list", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Adapters").unique().expect();
  });
  await step("clear the mod filter", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "/ pane-switcher").expect({ not: true });
  });
  await step("open layout search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter for the layout", () => terminal.write("workspace-bundle"), async () => {
    await locate(terminal, "/ workspace-bundle").unique().expect();
    await locate(terminal, "workspace-bundle").expect();
  });
  await step("apply the layout filter", () => terminal.write("\r"), async () => {
    await locate(terminal, /Adapters\s+\(2\)/).unique().expect();
    await locate(terminal, /▼ herdr-app\s+\(2\)/).unique().expect();
    await locate(terminal, /layout\s+workspace-bundle/).expect();
    await locate(terminal, "workspace-bundle").expect();
    await locate(terminal, "unmet").expect();
    await locate(terminal, "prerequisite").expect();
  });
  await step("inspect the layout prerequisite", () => terminal.write("\r"), async () => {
    await locate(terminal, "herdr-app/mod/link-opener").unique().expect();
    await locate(terminal, /unmet\s+requires/).unique().expect();
    await locate(terminal, "runtime evidence: not exercised").unique().expect();
  });
  await step("return to the layout list", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Adapters").unique().expect();
  });
  await step("clear the layout filter", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "/ workspace-bundle").expect({ not: true });
  });
  await step("open theme search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter for the theme", () => terminal.write("midnight-theme"), async () => {
    await locate(terminal, "/ midnight-theme").unique().expect();
    await locate(terminal, "midnight-theme").expect();
  });
  await step("apply the theme filter", () => terminal.write("\r"), async () => {
    await locate(terminal, /Adapters\s+\(2\)/).unique().expect();
    await locate(terminal, /theme\s+midnight-theme/).expect();
    await locate(terminal, "midnight-theme").expect();
    await locate(terminal, "not-configured").expect();
  });
  await step("inspect the unverified theme", () => terminal.write("\r"), async () => {
    await locate(terminal, "not-configured").unique().expect();
    await locate(terminal, "unverified").unique().expect();
    await locate(terminal, "runtime evidence: not exercised").unique().expect();
  });
  await step("return to the theme list", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Adapters").unique().expect();
  });
  await step("clear the theme filter", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "/ midnight-theme").expect({ not: true });
  });
  await step("open failed package search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter by failed package name", () => terminal.write("helper-preview"), async () => {
    await locate(terminal, "/ helper-preview").unique().expect();
  });
  await step("show failed verification in the selected row", () => terminal.write("\r"), async () => {
    await locate(terminal, "helper-preview").expect();
    await locate(terminal, "verification failed").expect();
    await locate(terminal, "✗").unique().expect();
    await locate(terminal, /Status:\s*verification failed/).unique().expect();
  });
  await step("inspect failed package evidence", () => terminal.write("\r"), async () => {
    await locate(terminal, "runtime evidence: not exercised").unique().expect();
    const screen = await terminal.text();
    assert.ok(
      screen.replace(/\s+/g, "").includes("check:initial-load(eager-package-load),failed(unverified)"),
      screen,
    );
  });
  await step("return to failed package list", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Adapters").unique().expect();
  });
  await step("clear failed package filter", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "/ helper-preview").expect({ not: true });
  });
  await step("open collision search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter for the unowned collision", () => terminal.write("queue-board"), async () => {
    await locate(terminal, "/ queue-board").unique().expect();
    await locate(terminal, "queue-board").expect();
  });
  await step("apply the collision filter", () => terminal.write("\r"), async () => {
    await locate(terminal, /Adapters\s+\(2\)/).unique().expect();
    await locate(terminal, /mod\s+queue-board/).expect();
    await locate(terminal, "queue-board").expect();
    await locate(terminal, "unowned").expect();
  });
  await step("inspect the unowned collision", () => terminal.write("\r"), async () => {
    await locate(terminal, "unowned collision:").unique().expect();
    const screen = await terminal.text();
    assert.ok(screen.replace(/\s+/g, "").includes(`unownedcollision:${collisionPath.replace(/\s+/g, "")}`), screen);
  });
  await step("view collision remediation", () => terminal.write("\x1b[6~"), async () => {
    await locate(terminal, /adopt or overwrite it\./).unique().expect();
    const screen = await terminal.text();
    assert.ok(screen.replace(/\s+/g, "").includes("AgentMarketplacewillnotadoptoroverwriteit."), screen);
  });
  await step("return to the list", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Adapters").unique().expect();
  });
  await step("clear the collision filter", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "/ queue-board").expect({ not: true });
  });
  const repositoryConfigPath = path.join(fixture.repo, ".agents", "config.yaml");
  const repositoryLockPath = path.join(fixture.repo, ".agents", "lock.yaml");
  const userLockPath = path.join(fixture.home, ".agents", "lock.yaml");
  const repositoryConfig = fs.readFileSync(repositoryConfigPath);
  const repositoryLock = fs.readFileSync(repositoryLockPath);
  const userLock = fs.readFileSync(userLockPath);
  const missingSelectionConfig = repositoryConfig.toString("utf8").replace(
    "      - skill/beta-skill\n",
    "      - skill/beta-skill\n      - skill/missing-place-warning\n",
  );
  assert.notEqual(missingSelectionConfig, repositoryConfig.toString("utf8"));
  const movedRoot = path.join(fixture.root, "herdr-app-unavailable");
  fs.writeFileSync(repositoryConfigPath, missingSelectionConfig);
  fs.renameSync(fixture.env.HERDR_APP_HOME!, movedRoot);
  await step("reload with independent inspection warnings", () => terminal.write("r"), async () => {
    await locate(terminal, "missing-place-warning").unique().expect();
  });
  await step("open both inspection warnings", () => terminal.write("e"), async () => {
    await locate(terminal, /skill "missing-place-warning" was selected but not found/).unique().expect();
    await locate(terminal, "target.place.ownership-unavailable: target herdr-app:").unique().expect();
    assert.deepEqual(fs.readFileSync(repositoryLockPath), repositoryLock);
    assert.deepEqual(fs.readFileSync(userLockPath), userLock);
    assert.deepEqual(fs.readFileSync(path.join(movedRoot, "mods", "queue-board", "main.js")), unmanaged);
  });
  await step("close inspection warnings", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Adapters").unique().expect();
  });
  fs.renameSync(movedRoot, fixture.env.HERDR_APP_HOME!);
  fs.writeFileSync(repositoryConfigPath, repositoryConfig);
  await step("reload restored fixture", () => terminal.write("r"), async () => {
    await locate(terminal, /~ \d+ out of sync/).unique().expect();
  });
  const paneSwitcherPath = path.join(fixture.env.HERDR_APP_HOME!, "mods", "pane-switcher", "main.js");
  const deployedPaneSwitcher = fs.readFileSync(paneSwitcherPath);
  const userConfigPath = path.join(fixture.home, ".agents", "config.yaml");
  const restoredUserConfig = fs.readFileSync(userConfigPath, "utf8");
  const queueBoardInclude = restoredUserConfig.match(/^      - \S*herdr-app\.mod\/queue-board\n/m);
  assert.ok(queueBoardInclude, "fixture user config must select the queue-board collision");
  const withoutQueueBoard = restoredUserConfig.replace(queueBoardInclude[0], "");
  assert.notEqual(withoutQueueBoard, restoredUserConfig);
  const removeLockResource = (lockText: string, name: string): string => {
    const lines = lockText.split("\n");
    let itemStart = -1;
    for (let i = 0; i < lines.length; i++) {
      if (/^\s+- /.test(lines[i])) itemStart = i;
      if (new RegExp(`\\bname: ${name}\\s*$`).test(lines[i]) && itemStart >= 0) {
        const indent = lines[itemStart].match(/^\s*/)![0].length;
        let end = lines.length;
        for (let j = itemStart + 1; j < lines.length; j++) {
          if (!lines[j].trim()) continue;
          if (lines[j].match(/^\s*/)![0].length <= indent) { end = j; break; }
        }
        lines.splice(itemStart, end - itemStart);
        return lines.join("\n");
      }
    }
    assert.fail(`lock resource ${name} not found`);
  };
  const lockWithoutQueueBoard = removeLockResource(userLock.toString("utf8"), "queue-board");
  assert.notEqual(lockWithoutQueueBoard, userLock.toString("utf8"));
  const collapse = (text: string) => text.replace(/\s+/g, "");
  const awaitSyncRefusal = async (evidence: string) => {
    // s must reach real dependency sync and surface the specific planner
    // refusal in the recorded sync diagnostic — never the in-sync toast.
    await locate(terminal, /! \d+ errors?/).expect({ timeout: 30_000 });
    terminal.write("e");
    const deadline = Date.now() + 15_000;
    while (Date.now() < deadline) {
      const flat = collapse(await terminal.text());
      assert.equal(flat.includes("alreadyinsync"), false,
        "pressing s fell back to the already-in-sync toast");
      if (flat.includes("placeupsertrefused") && flat.includes(collapse(evidence))) {
        return;
      }
      await new Promise((resolve) => setTimeout(resolve, 250));
    }
    assert.fail(`sync diagnostic never showed the place upsert refusal for ${evidence}: ${collapse(await terminal.text())}`);
  };
  const closeDiagnostics = async () => {
    terminal.write("\x1b");
    await locate(terminal, "esc/e close").expect({ not: true });
  };
  await step("s completes with the refused queue-board upsert", () => terminal.write("s"), async () => {
    await locate(terminal, "Sync complete:").expect({ timeout: 30_000 });
    assert.deepEqual(fs.readFileSync(collisionPath), unmanaged,
      "collision refusal must preserve the unmanaged file");
  });
  await step("queue-board collision remains visible as a warning", () => terminal.write("e"), async () => {
    let sawCollision = false;
    let sawPath = false;
    await scanWarningFrames((frame) => {
      sawCollision ||= frame.includes("target.place.collision");
      sawPath ||= collapse(frame).includes("mods/queue-board/main.js:unownedpathisoccupied");
    });
    assert.equal(sawCollision, true, "the refused package must retain its collision diagnostic");
    assert.equal(sawPath, true, "the warning must identify the refused queue-board path");
    await closeDiagnostics();
    assert.deepEqual(fs.readFileSync(collisionPath), unmanaged,
      "the soft collision refusal must preserve the unmanaged file");
  });
  fs.writeFileSync(paneSwitcherPath, Buffer.concat([deployedPaneSwitcher, Buffer.from("// user tamper\n")]));
  const tamperedPaneSwitcher = fs.readFileSync(paneSwitcherPath);
  fs.writeFileSync(userConfigPath, withoutQueueBoard);
  fs.writeFileSync(userLockPath, lockWithoutQueueBoard);
  await step("reload with drifted owned file and no collision selection", () => terminal.write("r"), async () => {
    await locate(terminal, "Reloaded").unique().expect({ timeout: 30_000 });
    await locate(terminal, "~ drift unavailable").unique().expect();
  });
  await step("s refuses the drifted owned pane-switcher file", () => terminal.write("s"), async () => {
    await awaitSyncRefusal("mods/pane-switcher/main.js: owned file drifted");
    await closeDiagnostics();
    assert.deepEqual(fs.readFileSync(paneSwitcherPath), tamperedPaneSwitcher,
      "owned-file refusal must preserve the drifted file");
    assert.deepEqual(fs.readFileSync(collisionPath), unmanaged);
  });
  fs.writeFileSync(paneSwitcherPath, deployedPaneSwitcher);
  fs.writeFileSync(userConfigPath, restoredUserConfig);
  fs.writeFileSync(userLockPath, userLock);
  await step("reload the restored fixture", () => terminal.write("r"), async () => {
    await locate(terminal, "Reloaded").unique().expect({ timeout: 30_000 });
  });
  const reviewSource = path.join(fixture.root, "review-source");
  const reviewConfig = (locators: string[], addBrokenTarget: boolean) => {
    let updated = restoredUserConfig;
    if (addBrokenTarget) {
      const targetLine = updated.match(/^targets: \[([^\]]*)\]$/m);
      assert.ok(targetLine, "restored user config must contain its targets list");
      updated = updated.replace(targetLine[0], `targets: [${targetLine[1]}, broken-app]`);
    }
    updated = updated.replace(
      /^sources:\n/m,
      `sources:\n  review: {directory: ${JSON.stringify(reviewSource)}}\n`,
    );
    updated = updated.replace(
      /^resources:\n/m,
      `resources:\n  review:\n    include:\n${locators.map((locator) => `      - ${locator}\n`).join("")}`,
    );
    return updated;
  };
  const reviewKeysPath = path.join(fixture.env.HERDR_APP_HOME!, "keys.json");
  const reviewKeys = fs.readFileSync(reviewKeysPath);
  const reviewReloadMarkerPath = path.join(fixture.env.HERDR_APP_HOME!, "mods", "review-reload", "main.js");
  const reviewReloadMarker = fs.readFileSync(reviewReloadMarkerPath);
  fs.writeFileSync(userConfigPath, reviewConfig([
    "herdr-app.mod/review-reload",
    "herdr-app.shortcuts/review-shortcuts",
  ], false));
  await step("reload aggregate-only direct package", () => terminal.write("r"), async () => {
    await locate(terminal, "Reloaded").unique().expect({ timeout: 30_000 });
  });
  await step("open direct reload marker search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter direct reload marker", () => terminal.write("review-reload"), async () => {
    await locate(terminal, "/ review-reload").unique().expect();
  });
  await step("confirm direct reload marker collision", () => terminal.write("\r"), async () => {
    await locate(terminal, /Adapters\s+\(2\)/).unique().expect();
    await locate(terminal, /mod\s+review-reload/).expect();
    await locate(terminal, "review-reload").expect();
    await locate(terminal, "unowned").expect();
    assert.deepEqual(fs.readFileSync(reviewReloadMarkerPath), reviewReloadMarker);
  });
  await step("clear direct reload marker search", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Adapters").unique().expect();
    await locate(terminal, "/ review-reload").expect({ not: true });
  });
  await step("open review package search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter review packages", () => terminal.write("review"), async () => {
    await locate(terminal, "/ review").unique().expect();
  });
  await step("confirm aggregate package is not a whole-file collision", () => terminal.write("\r"), async () => {
    await locate(terminal, /enter apply/).expect({ not: true });
    await locate(terminal, /mod\s+review-reload/).expect();
    await locate(terminal, "review-reload").expect();
    await locate(terminal, /unowned\s+collision/).expect();
    await locate(terminal, /herdr-app\/shortcuts/).expect({ not: true });
    assert.deepEqual(fs.readFileSync(reviewKeysPath), reviewKeys);
  });
  await step("clear review package search", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Adapters").unique().expect();
    await locate(terminal, "/ review").expect({ not: true });
  });
  await step("open aggregate package search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter aggregate package", () => terminal.write("review-shortcuts"), async () => {
    await locate(terminal, "/ review-shortcuts").unique().expect();
  });
  await step("confirm aggregate search has no collision", () => terminal.write("\r"), async () => {
    await locate(terminal, /enter apply/).expect({ not: true });
    await locate(terminal, /\/ review-shortcuts\s+1 match\b/).unique().expect();
    await locate(terminal, /Adapters\s+\(1\)/).unique().expect();
    await locate(terminal, "unowned").expect({ not: true });
    assert.deepEqual(fs.readFileSync(reviewKeysPath), reviewKeys);
  });
  await step("clear aggregate package search", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Adapters").unique().expect();
    await locate(terminal, "/ review-shortcuts").expect({ not: true });
  });

  fs.writeFileSync(userConfigPath, reviewConfig([
    "adapter/broken-app",
    "broken-app.mod/missing",
    "herdr-app.shortcuts/review-shortcuts",
  ], true));
  await step("open broken-app search before reload", () => terminal.write("/"), async () => {
    await locate(terminal, /enter apply/).unique().expect();
  });
  await step("filter for the not-yet-loaded broken-app row", () => terminal.write("broken-app"), async () => {
    await locate(terminal, "/ broken-app").unique().expect();
  });
  await step("confirm broken-app is absent before reload", () => terminal.write("\r"), async () => {
    await locate(terminal, /enter apply/).expect({ not: true });
    await locate(terminal, "Adapter broken-app").expect({ not: true });
  });
  await step("reload reveals the broken-app status row", () => terminal.write("r"), async () => {
    await locate(terminal, "Adapter broken-app").unique().expect({ timeout: 30_000 });
    await locate(terminal, /enabled · trusted/).unique().expect();
  });
  await step("clear broken-app status search", () => terminal.write("\x1b"), async () => {
    await locate(terminal, /\/ broken-app/).expect({ not: true });
  });
  await step("open target inspection warnings", () => terminal.write("e"), async () => {
    await locate(terminal, /Warnings \(\d+\)/).unique().expect();
  });
  await step("check target-specific inspection warnings across the overlay", () => {}, async () => {
    let sawBrokenAppWarning = false;
    await scanWarningFrames((frame) => {
      sawBrokenAppWarning ||= /target\.place\.package-inspection-unavailable:\s*target broken-app:/.test(frame);
      assert.doesNotMatch(frame, /target\.place\.package-inspection-unavailable:\s*target herdr-app:/);
    });
    assert.equal(sawBrokenAppWarning, true,
      "the missing direct package must produce an inspection warning for broken-app");
  });
  await step("close the target warning", closeDiagnostics, () => {});
  await step("open queue-board collision search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter the unrelated queue-board collision", () => terminal.write("queue-board"), async () => {
    await locate(terminal, "/ queue-board").unique().expect();
  });
  await step("retain collision guidance for the complete target", () => terminal.write("\r"), async () => {
    await locate(terminal, /Adapters\s+\(2\)/).unique().expect();
    await locate(terminal, /mod\s+queue-board/).expect();
    await locate(terminal, "queue-board").expect();
    await locate(terminal, "unowned").expect();
    assert.deepEqual(fs.readFileSync(collisionPath), unmanaged);
    assert.deepEqual(fs.readFileSync(repositoryLockPath), repositoryLock);
    assert.deepEqual(fs.readFileSync(userLockPath), userLock);
    assert.deepEqual(fs.readFileSync(reviewKeysPath), reviewKeys);
  });
  fs.writeFileSync(userConfigPath, reviewConfig([
    "herdr-app.mod/review-reload",
    "herdr-app.shortcuts/review-shortcuts",
  ], false).replace(queueBoardInclude[0], ""));
  fs.writeFileSync(userLockPath, lockWithoutQueueBoard);
  fs.rmSync(reviewReloadMarkerPath);
  const unmanagedReviewKeys = Buffer.from(
    '{"global":{"user":{"key":"alt+u"},"review-shortcut":{"key":"alt+r"}}}',
  );
  fs.writeFileSync(reviewKeysPath, unmanagedReviewKeys);
  await step("reload with the pending trusted direct package", () => terminal.write("r"), async () => {
    await locate(terminal, "Reloaded").unique().expect({ timeout: 30_000 });
  });
  await step("s publishes the pending place plan", () => terminal.write("s"), async () => {
    await locate(terminal, "Sync complete:").expect({ timeout: 30_000 });
    assert.equal(fs.readFileSync(reviewReloadMarkerPath).toString("utf8"), "export const review = true\n",
      "s must deploy the review-reload payload");
    assert.deepEqual(fs.readFileSync(collisionPath), unmanaged,
      "the deselected queue-board collision file must stay untouched");
    assert.deepEqual(fs.readFileSync(paneSwitcherPath), deployedPaneSwitcher);
    assert.deepEqual(fs.readFileSync(reviewKeysPath), unmanagedReviewKeys,
      "the aggregate refusal must preserve the unmanaged same-key entry");
  });
  await step("open warnings after sync", () => terminal.write("e"), () => {});
  await step("aggregate refusal and untrusted adapter warnings remain visible", () => {}, async () => {
    let sawAggregateRefusal = false;
    let sawTrustReminder = false;
    await scanWarningFrames((frame) => {
      sawAggregateRefusal ||= frame.includes("target.place.aggregate-conflict") &&
        frame.includes("aggregate key collides with an unmanaged entry");
      sawTrustReminder ||= /agent-marketplace adapter trust pending-app --\s*enable/.test(frame);
    });
    assert.equal(sawAggregateRefusal, true, "the same-key aggregate refusal must be diagnosed");
    assert.equal(sawTrustReminder, true, "the untrusted adapter must retain its exact trust reminder");
    assert.deepEqual(fs.readFileSync(reviewKeysPath), unmanagedReviewKeys,
      "the aggregate refusal diagnostic must correspond to unchanged keys.json bytes");
    assert.equal(fs.existsSync(path.join(fixture.home, "pending-app", "mods", "pending-helper", "main.js")), false,
      "untrusted adapter packages must not be deployed by sync");
  });
  await step("close warnings after sync", closeDiagnostics, () => {});
  await step("aggregate refusal leaves one settled out-of-sync item", () => {}, async () => {
    await locate(terminal, "~ 1 out of sync").unique().expect();
    assert.deepEqual(fs.readFileSync(reviewKeysPath), unmanagedReviewKeys);
  });
  await step("clear the settled queue-board filter", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "/ queue-board").expect({ not: true });
  });
  // Seed a clean selected sibling and one unowned destination, then run a real
  // sync: the clean resource must place and appear while the colliding bytes
  // stay refused and untouched.
  const collisionPackage = (name: string, adapter = "herdr-app") => {
    const packageRoot = path.join(reviewSource, "resources", adapter, "mod", name);
    fs.mkdirSync(path.join(packageRoot, "payload"), { recursive: true });
    fs.writeFileSync(
      path.join(packageRoot, "agent-marketplace.yaml"),
      `{adapter_id: ${adapter}, kind: ${adapter}/mod, name: ${name}, files: [{source_path: main.js, destination_path: mods/${name}/main.js}]}\n`,
    );
    fs.writeFileSync(path.join(packageRoot, "payload", "main.js"), `export const ${name.replace(/-/g, "")} = true\n`);
  };
  collisionPackage("collision-sibling");
  collisionPackage("collision-blocked");
  const blockedPath = path.join(fixture.env.HERDR_APP_HOME!, "mods", "collision-blocked", "main.js");
  fs.mkdirSync(path.dirname(blockedPath), { recursive: true });
  const blockedBytes = Buffer.from("unmanaged blocked bytes\n");
  fs.writeFileSync(blockedPath, blockedBytes);
  // The fixture's seeded ownership record has no proven parents, so dropping
  // its packages from the selection would force an unprovable retirement;
  // reset that record and leave the seeded files as unmanaged content. The
  // separately recorded adapter approval is unaffected.
  const canonicalTarget = fs.realpathSync(fixture.env.HERDR_APP_HOME!);
  const canonicalState = fs.realpathSync(fixture.stateDir);
  for (const entry of fs.readdirSync(path.join(canonicalState, "ownership"))) {
    const recordDir = path.join(canonicalState, "ownership", entry);
    const recordPath = path.join(recordDir, "state.json");
    if (!fs.existsSync(recordPath)) {
      continue;
    }
    const record = JSON.parse(fs.readFileSync(recordPath, "utf8"));
    if (record.canonical_root === canonicalTarget) {
      fs.rmSync(recordDir, { recursive: true, force: true });
    }
  }
  // Minimal fixture-only selection: no hosted pins and no intentionally
  // missing resources remain configured for the real sync.
  const collisionConfig = `apiVersion: agent-marketplace/v4
targets: [factory, herdr-app]
sources:
  review: {directory: ${JSON.stringify(reviewSource)}}
resources:
  review:
    include:
      - herdr-app.mod/collision-sibling
      - herdr-app.mod/collision-blocked
`;
  fs.writeFileSync(userConfigPath, collisionConfig);
  const collisionSync = await runAM(fixture, ["sync"], 60_000);
  assert.equal(collisionSync.status, 0, collisionSync.stderr || collisionSync.stdout);
  assert.match(`${collisionSync.stdout}\n${collisionSync.stderr}`, /collision-blocked|unowned path is occupied/,
    "sync must report the refused collision");
  assert.deepEqual(fs.readFileSync(blockedPath), blockedBytes);
  assert.equal(
    fs.readFileSync(path.join(fixture.env.HERDR_APP_HOME!, "mods", "collision-sibling", "main.js"), "utf8"),
    "export const collisionsibling = true\n",
  );
  await step("reload after collision-isolated sync", () => terminal.write("r"), async () => {
    await locate(terminal, "collision-sibling").expect({ timeout: 30_000 });
  });
  await step("open collision sibling search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter the placed sibling", () => terminal.write("collision-sibling"), async () => {
    await locate(terminal, "/ collision-sibling").unique().expect();
  });
  await step("confirm the sibling deployed alongside the refusal", () => terminal.write("\r"), async () => {
    await locate(terminal, /Adapters\s+\(2\)/).unique().expect();
    await locate(terminal, /mod\s+collision-sibling/).expect();
    await locate(terminal, "collision-sibling").expect();
    await locate(terminal, /unowned\s+collision/).expect({ not: true });
  });
  await step("inspect the deployed sibling evidence", () => terminal.write("\r"), async () => {
    await locate(terminal, /placement:\s*placed/).unique().expect();
    await locate(terminal, /pass(?:ed|e\s*d)/).unique().expect();
    await locate(terminal, /runtime\s+evidence:\s+not\s+exercised/).unique().expect();
  });
  await step("return to the list", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Adapters").unique().expect();
  });
  await step("clear sibling search", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "/ collision-sibling").expect({ not: true });
  });
  await step("open blocked resource search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter the refused resource", () => terminal.write("collision-blocked"), async () => {
    await locate(terminal, "/ collision-blocked").unique().expect();
  });
  await step("confirm the refusal is not conflated with other warnings", () => terminal.write("\r"), async () => {
    await locate(terminal, /Adapters\s+\(2\)/).unique().expect();
    await locate(terminal, "collision-blocked").expect();
    await locate(terminal, /unowned\s+collision/).expect();
    assert.deepEqual(fs.readFileSync(blockedPath), blockedBytes);
    assert.deepEqual(fs.readFileSync(collisionPath), unmanaged);
  });
  await step("clear refused resource search", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "/ collision-blocked").expect({ not: true });
  });
  collisionPackage("org-blocked", "broken-app");
  const orgBlockedRoot = path.join(fixture.env.HOME!, "broken-app");
  const orgBlockedPath = path.join(orgBlockedRoot, "mods", "org-blocked", "main.js");
  fs.mkdirSync(path.dirname(orgBlockedPath), { recursive: true });
  fs.writeFileSync(orgBlockedPath, blockedBytes);
  const profilePath = path.join(reviewSource, "adapters", "broken-app.yaml");
  const profile = `${fs.readFileSync(profilePath, "utf8")}\n# Use a new revision without a local receipt.\n`;
  fs.writeFileSync(profilePath, profile);
  const digest = `sha256:${createHash("sha256").update(profile).digest("hex")}`;
  writeOrganizationPretrust("broken-app", digest, orgBlockedRoot);
  const brokenAppConfig = collisionConfig.replace(
    "targets: [factory, herdr-app]",
    "targets: [factory, herdr-app, broken-app]",
  ).trimEnd() + "\n      - adapter/broken-app\n      - broken-app.mod/org-blocked\n";
  fs.writeFileSync(userConfigPath, brokenAppConfig);
  await step("widen for the paired pending-trust row", () => terminal.resize(160, 34), async () => {
    await locate(terminal, "~ 1 out of sync").unique().expect();
  });
  await step("reload with an organization-preapproved planner refusal", () => terminal.write("r"), async () => {
    await locate(terminal, /Adapter broken-app · enabled · pending-trust/).unique().expect({ timeout: 30_000 });
    await locate(terminal, "~ 2 out of sync").unique().expect();
  });
  await step("quit directly with broken-only drift", () => terminal.write("q"), async () => {
    assert.equal((await waitForExit(terminal)).exitCode, 0);
    assert.deepEqual(fs.readFileSync(collisionPath), unmanaged);
    assert.deepEqual(fs.readFileSync(blockedPath), blockedBytes);
    assert.deepEqual(fs.readFileSync(orgBlockedPath), blockedBytes);
  });
});

journey.test("updates and toggles direct adapter resources without changing organization policy", async (terminal) => {
  const fixture = journey.current();
  const userConfigPath = path.join(fixture.home, ".agents", "config.yaml");
  const userLockPath = path.join(fixture.home, ".agents", "lock.yaml");
  const organizationConfigPath = fixture.env.AGENT_MARKETPLACE_V3_ORG_CONFIG!;
  const reviewSource = path.join(fixture.root, "review-source");
  const userLock = fs.readFileSync(userLockPath);
  const reviewKeysPath = path.join(fixture.env.HERDR_APP_HOME!, "keys.json");
  const reviewKeys = fs.readFileSync(reviewKeysPath);
  const configFor = (locators: string[]): string => `apiVersion: agent-marketplace/v4
harnesses: [factory]
sources:
  review: {directory: ${JSON.stringify(reviewSource)}}
resources:
  review:
    include:
${locators.map((locator) => `      - ${locator}\n`).join("")}`;
  const selectedConfig = configFor(["adapter/herdr-app", "herdr-app.shortcuts/review-shortcuts"]);

  await step("settled direct-source baseline", () => {}, async () => {
    await locate(terminal, "~ in sync").unique().expect({ timeout: 30_000 });
  });
  await step("reload the selected direct scoped resource", async () => {
    fs.writeFileSync(organizationConfigPath, "apiVersion: agent-marketplace/v4\n");
    fs.writeFileSync(userConfigPath, selectedConfig);
    await terminal.write("r");
  }, async () => {
    await locate(terminal, "Reloaded").unique().expect({ timeout: 30_000 });
  });
  await step("open scoped-kind search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("search the slash-form scoped kind", () => terminal.write("herdr-app/shortcuts"), async () => {
    await locate(terminal, "/ herdr-app/shortcuts").unique().expect();
  });
  await step("apply search to the selected resource", () => terminal.write("\r"), async () => {
    await locate(terminal, "selected adapter resource").expect();
    await locate(terminal, /shortcuts\s+review-shortcuts/).expect();
  });
  await step("u updates while the scoped search stays active", () => terminal.write("u"), async () => {
    await locate(terminal, "Update complete").unique().expect({ timeout: 30_000 });
    await locate(terminal, "selected adapter resource").expect();
  });
  await step("space opens the user-scope direct-resource toggle", () => terminal.write(" "), async () => {
    await locate(terminal, "toggle global").unique().expect();
    await locate(terminal, "toggle project").expect({ not: true });
    await locate(terminal, "toggle local").expect({ not: true });
  });
  await step("user toggle removes the configured request", () => terminal.write("g"), async () => {
    await locate(terminal, "Disabled review-shortcuts").unique().expect({ timeout: 30_000 });
    const updated = fs.readFileSync(userConfigPath, "utf8");
    assert.doesNotMatch(updated, /herdr-app\.shortcuts\/review-shortcuts/);
    assert.match(updated, /adapter\/herdr-app/);
    assert.deepEqual(fs.readFileSync(userLockPath), userLock);
    assert.deepEqual(fs.readFileSync(reviewKeysPath), reviewKeys);
  });
  await step("profile-only selection keeps the resource available", () => {}, async () => {
    await locate(terminal, "available adapter resource").expect();
  });
  await step("space opens the available resource toggle", () => terminal.write(" "), async () => {
    await locate(terminal, "toggle global").unique().expect();
  });
  await step("user toggle re-adds the configured request", () => terminal.write("g"), async () => {
    await locate(terminal, "Enabled review-shortcuts").unique().expect({ timeout: 30_000 });
    const updated = fs.readFileSync(userConfigPath, "utf8");
    assert.equal(updated.match(/^ {6}- herdr-app\.shortcuts\/review-shortcuts$/gm)?.length, 1);
    assert.match(updated, /^ {6}- adapter\/herdr-app$/m);
    assert.deepEqual(fs.readFileSync(userLockPath), userLock);
    assert.deepEqual(fs.readFileSync(reviewKeysPath), reviewKeys);
  });

  const organizationConfig = `apiVersion: agent-marketplace/v4
harnesses: [factory]
sources:
  review: {directory: ${JSON.stringify(reviewSource)}}
resources:
  review:
    include:
      - herdr-app.shortcuts/review-shortcuts
`;
  fs.writeFileSync(organizationConfigPath, organizationConfig);
  const organizationBytes = fs.readFileSync(organizationConfigPath);
  await step("old reload feedback is absent before organization reload", () => {}, async () => {
    await locate(terminal, "Reloaded").expect({ not: true });
  });
  await step("reload the organization-selected duplicate", () => terminal.write("r"), async () => {
    await locate(terminal, "Reloaded").unique().expect({ timeout: 30_000 });
    await locate(terminal, "selected adapter resource").expect();
  });
  await step("space opens the user exclusion toggle", () => terminal.write(" "), async () => {
    await locate(terminal, "toggle global").unique().expect();
  });
  await step("exclude only the organization-selected direct resource", () => terminal.write("g"), async () => {
    await locate(terminal, "available adapter resource").expect({ timeout: 30_000 });
    const updated = fs.readFileSync(userConfigPath, "utf8");
    const include = updated.match(/include:\s*\n((?:\s+-[^\n]*\n)+)/)?.[1] ?? "";
    const exclude = updated.match(/exclude:\s*\n((?:\s+-[^\n]*\n)+)/)?.[1] ?? "";
    assert.doesNotMatch(include, /herdr-app\.shortcuts\/review-shortcuts/);
    assert.match(exclude, /herdr-app\.shortcuts\/review-shortcuts/);
    assert.deepEqual(fs.readFileSync(organizationConfigPath), organizationBytes);
    assert.deepEqual(fs.readFileSync(userLockPath), userLock);
    assert.deepEqual(fs.readFileSync(reviewKeysPath), reviewKeys);
  });
  await step("quit", () => terminal.write("q"), async () => {
    await waitForExit(terminal);
  });
});
