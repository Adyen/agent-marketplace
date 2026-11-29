import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { after, before } from "node:test";
import process from "node:process";

import { defineFixture, locate, step, waitForExit } from "./helpers.js";
import { createMarketplaceStub, type MarketplaceStub } from "./marketplace-stub.js";

const journey = defineFixture("herdr-app-place", ["tui"], 80, 24);
let marketplaceStub: MarketplaceStub | undefined;
before(async () => {
  await journey.setup();
  marketplaceStub = await createMarketplaceStub();
  const fixture = journey.current();
  const marketplaceCacheRoot = path.join(fixture.cacheDir, "marketplace");
  for (const directory of [fixture.env.XDG_CONFIG_HOME, fixture.env.XDG_STATE_HOME, fixture.stateDir, marketplaceCacheRoot]) {
    fs.mkdirSync(directory, { recursive: true });
  }
  const home = fs.realpathSync(fixture.home);
  const xdgConfigHome = fs.realpathSync(fixture.env.XDG_CONFIG_HOME);
  const xdgStateHome = fs.realpathSync(fixture.env.XDG_STATE_HOME);
  const stateRoot = fs.realpathSync(fixture.stateDir);
  const cacheRoot = fs.realpathSync(marketplaceCacheRoot);
  const goModuleCache = execFileSync("go", ["env", "GOMODCACHE"], { encoding: "utf8" }).trim();
  const requestedRoot = path.join(home, "herdr-app");
  fs.mkdirSync(requestedRoot, { recursive: true });
  const targetRoot = fs.realpathSync(requestedRoot);
  const bin = path.join(fixture.root, "bin");
  fixture.env.HOME = home;
  fixture.env.XDG_CONFIG_HOME = xdgConfigHome;
  fixture.env.XDG_STATE_HOME = xdgStateHome;
  fixture.env.HERDR_APP_HOME = targetRoot;
  fixture.env.PATH = `${bin}${path.delimiter}${fixture.env.PATH}`;
  const repositoryRoot = process.env.AM_TUI_QA_REPO_ROOT;
  if (!repositoryRoot) throw new Error("repository root is unavailable");
  execFileSync("go", [
    "run", "./tools/tui-qa/place_fixture.go", fixture.root, home, stateRoot, targetRoot, cacheRoot,
    marketplaceStub.url, marketplaceStub.instanceID, marketplaceStub.registryID, marketplaceStub.registrySlug,
  ], {
    cwd: repositoryRoot,
    env: {
      ...process.env,
      HOME: home,
      XDG_CONFIG_HOME: xdgConfigHome,
      XDG_STATE_HOME: xdgStateHome,
      HERDR_APP_HOME: targetRoot,
      GOMODCACHE: goModuleCache,
      GOPROXY: "off",
      CGO_ENABLED: "0",
      PATH: `${bin}${path.delimiter}${process.env.PATH}`,
    },
    encoding: "utf8",
    timeout: 90_000,
  });
});
after(() => {
  marketplaceStub?.close();
  journey.cleanup();
});

// spec: target-profile-place/tui-guides-herdr-target-selection-approval-status-and-collision-remediation
journey.test("selected Herdr targets and package evidence are visible", async (terminal) => {
  await step("settled fixture baseline", () => {}, async () => {
    await locate(terminal, "beta-skill").expect({ timeout: 30_000 });
    await locate(terminal, "~ in sync").unique().expect();
  });
  const fixture = journey.current();
  const collisionPath = path.join(fixture.env.HERDR_APP_HOME!, "mods", "queue-board", "main.js");
  const unmanaged = fs.readFileSync(collisionPath);
  await step("selected place target and package states appear in the list", () => {}, async () => {
    await locate(terminal, "Place targets").unique().expect();
    await locate(terminal, "Target herdr-app").unique().expect();
    await locate(terminal, "pane-switcher").unique().expect();
    await locate(terminal, "passed").expect();
    await locate(terminal, "manual setup pending").expect();
    await locate(terminal, "workspace-bundle").unique().expect();
    await locate(terminal, /unmet\s+prerequisite/).expect();
    await locate(terminal, "midnight-theme").unique().expect();
    await locate(terminal, "not-configured").expect();
    await locate(terminal, "unowned collision").expect();
  });
  await step("harness modal shows the selected place target", () => terminal.write("H"), async () => {
    await locate(terminal, "herdr-app").unique().expect();
  });
  await step("close the target modal", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Target harnesses").expect({ not: true });
  });
  await step("open search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter for the approved target", () => terminal.write("approved"), async () => {
    await locate(terminal, "/ approved").unique().expect();
    await locate(terminal, "Target herdr-app").unique().expect();
  });
  await step("apply the target filter", () => terminal.write("\r"), async () => {
    await locate(terminal, /\/ approved\s+0 matches\b/).unique().expect();
    await locate(terminal, /Place targets\s+\(1\)/).unique().expect();
    await locate(terminal, "Target herdr-app").unique().expect();
  });
  await step("open the target detail", () => terminal.write("\r"), async () => {
    await locate(terminal, "target: herdr-app").unique().expect();
    await locate(terminal, "approval: approved").unique().expect();
    await locate(terminal, "canonical root:").unique().expect();
    await locate(terminal, "home/herdr-app").unique().expect();
    await locate(terminal, "installation:").unique().expect();
  });
  await step("return to the package list", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Place targets").unique().expect();
  });
  await step("clear the target filter", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "/ approved").expect({ not: true });
  });
  await step("open mod search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter for the verified mod", () => terminal.write("pane-switcher"), async () => {
    await locate(terminal, "/ pane-switcher").unique().expect();
    await locate(terminal, "pane-switcher").expect();
  });
  await step("apply the mod filter", () => terminal.write("\r"), async () => {
    await locate(terminal, /Place targets\s+\(1\)/).unique().expect();
    await locate(terminal, "herdr-app/mod pane-switcher").unique().expect();
    await locate(terminal, "passed").expect();
    await locate(terminal, "manual setup pending").expect();
  });
  await step("inspect the verified mod", () => terminal.write("\r"), async () => {
    await locate(terminal, "initial-load").unique().expect();
    await locate(terminal, "eager-package-load").unique().expect();
    await locate(terminal, /passe\s+d/).unique().expect();
    await locate(terminal, "pending manual setup").unique().expect();
    await locate(terminal, "runtime evidence: not exercised").unique().expect();
  });
  await step("return to the mod list", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Place targets").unique().expect();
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
    await locate(terminal, /Place targets\s+\(1\)/).unique().expect();
    await locate(terminal, "herdr-app/layout").unique().expect();
    await locate(terminal, "workspace-bundle").expect();
    await locate(terminal, /unmet\s+prerequisite/).expect();
  });
  await step("inspect the layout prerequisite", () => terminal.write("\r"), async () => {
    await locate(terminal, "herdr-app/mod/link-opener").unique().expect();
    await locate(terminal, /unmet\s+requires/).unique().expect();
    await locate(terminal, "runtime evidence: not exercised").unique().expect();
  });
  await step("return to the layout list", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Place targets").unique().expect();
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
    await locate(terminal, /Place targets\s+\(1\)/).unique().expect();
    await locate(terminal, "herdr-app/theme").unique().expect();
    await locate(terminal, "midnight-theme").expect();
    await locate(terminal, "not-configured").expect();
  });
  await step("inspect the unverified theme", () => terminal.write("\r"), async () => {
    await locate(terminal, "not-configured").unique().expect();
    await locate(terminal, "unverified").unique().expect();
    await locate(terminal, "runtime evidence: not exercised").unique().expect();
  });
  await step("return to the theme list", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Place targets").unique().expect();
  });
  await step("clear the theme filter", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "/ midnight-theme").expect({ not: true });
  });
  await step("open collision search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter for the unowned collision", () => terminal.write("queue-board"), async () => {
    await locate(terminal, "/ queue-board").unique().expect();
    await locate(terminal, "queue-board").expect();
  });
  await step("apply the collision filter", () => terminal.write("\r"), async () => {
    await locate(terminal, /Place targets\s+\(1\)/).unique().expect();
    await locate(terminal, "herdr-app/mod").unique().expect();
    await locate(terminal, "queue-board").expect();
    await locate(terminal, /unowned\s+collision/).expect();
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
    await locate(terminal, "Place targets").unique().expect();
  });
  await step("clear the collision filter", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "/ queue-board").expect({ not: true });
  });
  await step("quit", () => terminal.write("q"), async () => {
    assert.equal((await waitForExit(terminal)).exitCode, 0);
    assert.deepEqual(fs.readFileSync(collisionPath), unmanaged);
  });
});
