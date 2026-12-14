import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { after, before } from "node:test";
import process from "node:process";

import { defineFixture, locate, step, waitForExit } from "./helpers.js";
import { createMarketplaceStub, type MarketplaceStub } from "./marketplace-stub.js";
import { runAM } from "./process-helpers.js";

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
// spec: target-profile-place/missing-direct-package-preserves-unrelated-collision-guidance
// spec: target-profile-place/direct-aggregate-fragments-are-not-whole-file-collisions
// spec: tui-navigation/adapters-subgroup-resources-per-adapter-with-independent-folding-and-search
// spec: tui-navigation/harness-modal-preserves-adapters-and-adapter-rows-report-accurate-kind-drift-search-and-toggle-guards
journey.test("selected Herdr targets and package evidence are visible", async (terminal) => {
  await step("settled fixture baseline", () => {}, async () => {
    await locate(terminal, "beta-skill").expect({ timeout: 30_000 });
    await locate(terminal, "~ in sync").unique().expect();
  });
  await step("pending profile skips its uncached package archive", () => terminal.write("e"), async () => {
    await locate(terminal, /Warnings \(\d+\)/).unique().expect();
    const screen = await terminal.text();
    assert.doesNotMatch(screen, /pending-helper|place-archive-missing/);
  });
  await step("return from baseline warnings", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Adapters").unique().expect();
  });
  const fixture = journey.current();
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
    await locate(terminal, /unowned\s+collision/).expect();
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
    await locate(terminal, "home/pending-app").unique().expect();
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
    await locate(terminal, "home/herdr-app").unique().expect();
    await locate(terminal, "installation:").unique().expect();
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
    await locate(terminal, "herdr-app/mod").expect();
    await locate(terminal, "herdr-app.mod").expect();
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
    await locate(terminal, /passe\s+d/).unique().expect();
    await locate(terminal, "pending manual setup").unique().expect();
    await locate(terminal, "runtime evidence: not exercised").unique().expect();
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
    await locate(terminal, "herdr-app/layout").expect();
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
    await locate(terminal, "herdr-app/theme").expect();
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
    await locate(terminal, "herdr-app/mod").expect();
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
    await locate(terminal, "~ in sync").unique().expect();
  });
  const userConfigPath = path.join(fixture.home, ".agents", "config.yaml");
  const restoredUserConfig = fs.readFileSync(userConfigPath, "utf8");
  const reviewSource = path.join(fixture.root, "review-source");
  const reviewKeysPath = path.join(fixture.env.HERDR_APP_HOME!, "keys.json");
  const reviewKeys = fs.readFileSync(reviewKeysPath);
  const reviewReloadMarkerPath = path.join(fixture.env.HERDR_APP_HOME!, "mods", "review-reload", "main.js");
  const reviewReloadMarker = fs.readFileSync(reviewReloadMarkerPath);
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
    await locate(terminal, "herdr-app/mod").expect();
    await locate(terminal, "review-reload").expect();
    await locate(terminal, /unowned\s+collision/).expect();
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
    await locate(terminal, "herdr-app/mod").expect();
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
    await locate(terminal, /unowned\s+collision/).expect({ not: true });
    assert.deepEqual(fs.readFileSync(reviewKeysPath), reviewKeys);
  });
  const configuredToggleConfig = fs.readFileSync(userConfigPath, "utf8");
  assert.match(configuredToggleConfig, /^ {6}- herdr-app\.shortcuts\/review-shortcuts$/m,
    "user config must include the exact review-shortcuts request before the toggle");
  await step("space on the configured resource opens the user-scope toggle", () => terminal.write(" "), async () => {
    await locate(terminal, "toggle global").unique().expect();
    await locate(terminal, "toggle project").expect({ not: true });
    await locate(terminal, "toggle local").expect({ not: true });
  });
  await step("user toggle removes the configured request", () => terminal.write("g"), async () => {
    await locate(terminal, "Disabled review-shortcuts").unique().expect({ timeout: 30_000 });
    const updated = fs.readFileSync(userConfigPath, "utf8");
    assert.doesNotMatch(updated, /herdr-app\.shortcuts\/review-shortcuts/,
      "user config must drop the exact review-shortcuts request");
    assert.match(updated, /^ {6}- herdr-app\.mod\/review-reload$/m,
      "the sibling review-reload include must stay configured");
    assert.deepEqual(fs.readFileSync(userLockPath), userLock);
    assert.deepEqual(fs.readFileSync(reviewKeysPath), reviewKeys);
  });
  await step("selecting the adapter profile surfaces the removed resource for the search", async () => {
    fs.writeFileSync(userConfigPath, reviewConfig([
      "adapter/herdr-app",
      "herdr-app.mod/review-reload",
    ], false));
    await terminal.write("r");
  }, async () => {
    await locate(terminal, "Reloaded").unique().expect({ timeout: 30_000 });
    await locate(terminal, "/ review-shortcuts").unique().expect();
    await locate(terminal, "review-shortcuts").expect();
    await locate(terminal, "available adapter resource").unique().expect();
    const updated = fs.readFileSync(userConfigPath, "utf8");
    assert.doesNotMatch(updated, /herdr-app\.shortcuts\/review-shortcuts/,
      "user config must keep the removed review-shortcuts request absent");
  });
  await step("space on the available adapter resource opens the user-scope toggle", () => terminal.write(" "), async () => {
    await locate(terminal, "toggle global").unique().expect();
    await locate(terminal, "toggle project").expect({ not: true });
    await locate(terminal, "toggle local").expect({ not: true });
  });
  await step("user toggle re-adds the configured request", () => terminal.write("g"), async () => {
    await locate(terminal, "Enabled review-shortcuts").unique().expect({ timeout: 30_000 });
    const updated = fs.readFileSync(userConfigPath, "utf8");
    const includes = updated.match(/^ {6}- herdr-app\.shortcuts\/review-shortcuts$/gm);
    assert.equal(includes?.length, 1,
      "user config must contain exactly one review-shortcuts request");
    assert.match(updated, /^ {6}- herdr-app\.mod\/review-reload$/m,
      "the sibling review-reload include must stay configured");
    assert.match(updated, /^ {6}- adapter\/herdr-app$/m,
      "the adapter profile selection must stay configured");
    assert.deepEqual(fs.readFileSync(userLockPath), userLock);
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
  await step("reload with an unavailable direct package", async () => {
    await terminal.write("r");
    await locate(terminal, "⚠ 4 warnings").unique().expect({ timeout: 30_000 });
    await terminal.write("g");
  }, async () => {
    await locate(terminal, "Adapter broken-app").unique().expect();
  });
  await step("open target inspection warnings", () => terminal.write("e"), async () => {
    await locate(terminal, /Warnings \(\d+\)/).unique().expect();
  });
  await step("scroll to the affected target's inspection warning", () => terminal.write("\x1b[6~"), async () => {
    await locate(terminal, /target\.place\.package-inspection-unavailable:\s*target broken-app:/).unique().expect();
    await locate(terminal, /target\.place\.package-inspection-unavailable:\s*target herdr-app:/).expect({ not: true });
  });
  await step("close the target warning", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Adapters").unique().expect();
  });
  await step("open queue-board collision search", () => terminal.write("/"), async () => {
    await locate(terminal, /\/ {20,}/).unique().expect();
  });
  await step("filter the unrelated queue-board collision", () => terminal.write("queue-board"), async () => {
    await locate(terminal, "/ queue-board").unique().expect();
  });
  await step("retain collision guidance for the complete target", () => terminal.write("\r"), async () => {
    await locate(terminal, /Adapters\s+\(2\)/).unique().expect();
    await locate(terminal, "herdr-app/mod").expect();
    await locate(terminal, "queue-board").expect();
    await locate(terminal, /unowned\s+collision/).expect();
    assert.deepEqual(fs.readFileSync(collisionPath), unmanaged);
    assert.deepEqual(fs.readFileSync(repositoryLockPath), repositoryLock);
    assert.deepEqual(fs.readFileSync(userLockPath), userLock);
    assert.deepEqual(fs.readFileSync(reviewKeysPath), reviewKeys);
  });
  await step("clear the settled queue-board filter", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "/ queue-board").expect({ not: true });
  });
  // Seed a clean selected sibling and one unowned destination, then run a real
  // sync: the clean resource must place and appear while the colliding bytes
  // stay refused and untouched.
  const collisionPackage = (name: string) => {
    const packageRoot = path.join(reviewSource, "resources", "herdr-app", "mod", name);
    fs.mkdirSync(path.join(packageRoot, "payload"), { recursive: true });
    fs.writeFileSync(
      path.join(packageRoot, "agent-marketplace.yaml"),
      `{adapter_id: herdr-app, kind: herdr-app/mod, name: ${name}, files: [{source_path: main.js, destination_path: mods/${name}/main.js}]}\n`,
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
  fs.writeFileSync(userConfigPath, `apiVersion: agent-marketplace/v4
targets: [factory, herdr-app]
sources:
  review: {directory: ${JSON.stringify(reviewSource)}}
resources:
  review:
    include:
      - herdr-app.mod/collision-sibling
      - herdr-app.mod/collision-blocked
`);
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
    await locate(terminal, "herdr-app/mod").expect();
    await locate(terminal, "collision-sibling").expect();
    await locate(terminal, /unowned\s+collision/).expect({ not: true });
  });
  await step("inspect the deployed sibling evidence", () => terminal.write("\r"), async () => {
    await locate(terminal, "placement: placed").unique().expect();
    await locate(terminal, /passe\s+d/).unique().expect();
    await locate(terminal, "runtime evidence: not exercised").unique().expect();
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
  await step("quit", () => terminal.write("q"), async () => {
    assert.equal((await waitForExit(terminal)).exitCode, 0);
    assert.deepEqual(fs.readFileSync(collisionPath), unmanaged);
    assert.deepEqual(fs.readFileSync(blockedPath), blockedBytes);
  });
});
