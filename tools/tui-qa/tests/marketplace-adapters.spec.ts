import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { after, before } from "node:test";
import process from "node:process";

import { defineFixture, expectSearchOpen, locate, step, waitForExit } from "./helpers.js";

// spec: tui-navigation/browse-search-and-toggle-a-marketplace-adapter-resource-from-the-tui
const journey = defineFixture("marketplace-adapters", ["tui"], 80, 24, { marketplaceDiscovery: "adapters" });
let adapterDoc: any;
before(async () => {
  await journey.setup();
  const fixture = journey.current();
  const repositoryRoot = process.env.AM_TUI_QA_REPO_ROOT;
  if (!repositoryRoot) throw new Error("repository root is unavailable");
  const goModuleCache = execFileSync("go", ["env", "GOMODCACHE"], { encoding: "utf8" }).trim();
  if (!fixture.marketplaceURL || !fixture.setMarketplaceAdapterFixture) throw new Error("adapter Marketplace stub is unavailable");
  const fixtureJSON = execFileSync("go", [
    "run", "./tools/tui-qa/placefixturegen", fixture.marketplaceURL, "tui-qa-marketplace", "tui-qa-registry", "tools",
  ], {
    cwd: repositoryRoot,
    env: { ...process.env, GOMODCACHE: goModuleCache, GOPROXY: "off", CGO_ENABLED: "0" },
    encoding: "utf8",
    timeout: 90_000,
  });
  adapterDoc = JSON.parse(fixtureJSON);
  fixture.setMarketplaceAdapterFixture(adapterDoc);
});
after(journey.cleanup);

const userConfigPath = (j: typeof journey): string => path.join(j.current().home, ".agents", "config.yaml");
const userLockPath = (j: typeof journey): string => path.join(j.current().home, ".agents", "lock.yaml");
const readOptional = (file: string): string | undefined => (fs.existsSync(file) ? fs.readFileSync(file, "utf8") : undefined);
const stateFiles = (j: typeof journey): { config?: string; lock?: string } => ({
  config: readOptional(userConfigPath(j)),
  lock: readOptional(userLockPath(j))
});
const assertStateUnchanged = (j: typeof journey, before: { config?: string; lock?: string }): void => {
  const after = stateFiles(j);
  assert.equal(after.config, before.config, "user config changed");
  assert.equal(after.lock, before.lock, "user lock changed");
};
// Adapter enablement would appear as a `targets:` entry and trust as a local
// approval receipt under the sandbox state root; selection writes neither.
const assertNoAdapterTrustOrEnable = (j: typeof journey): void => {
  const fixture = j.current();
  const config = readOptional(userConfigPath(j)) ?? "";
  const targets = /^[ \t]*targets:[ \t]*(.*)$/m.exec(config)?.[1] ?? "";
  assert.doesNotMatch(targets, /herdr-app/, "selection must not enable the adapter target");
  const stateRoot = path.join(fixture.root, "xdg", "state");
  const receipts = fs.existsSync(stateRoot)
    ? fs.readdirSync(stateRoot).filter((name) => name.startsWith("target-approval-"))
    : [];
  assert.deepEqual(receipts, [], "selection must not write an adapter approval receipt");
};

journey.test("searches, consents, installs, and removes a Marketplace adapter resource", async (terminal) => {
  const fixture = journey.current();
  await step("settled fixture baseline shows the startup Available rows", () => {}, async () => {
    await locate(terminal, "~ in sync").unique().expect({ timeout: 30_000 });
    await locate(terminal, "toggle-grid").expect({ timeout: 30_000 });
    await locate(terminal, "herdr-app").expect();
  });

  const configPath = userConfigPath(journey);
  const lockPath = userLockPath(journey);
  const baseline = stateFiles(journey);

  await step("open search", () => terminal.write("/"), async () => {
    await expectSearchOpen(terminal);
  });
  await step("search the scoped adapter resource", () => terminal.write("toggle-grid"), async () => {
    await locate(terminal, "toggle-grid").expect({ timeout: 10_000 });
  });
  await step("apply the search", () => terminal.write("\r"), async () => {
    await locate(terminal, "1 match · esc clear").expect();
    await locate(terminal, "herdr-app.mod").expect();
  });
  await step("adapter resource opens the user-scope toggle", () => terminal.write(" "), async () => {
    await locate(terminal, '"toggle-grid"').expect();
    await locate(terminal, "toggle global").unique().expect();
    await locate(terminal, "toggle project").expect({ not: true });
    await locate(terminal, "toggle local").expect({ not: true });
  });
  await step("select user scope", () => terminal.write("g"), async () => {
    await locate(terminal, "1 security finding").expect({ timeout: 30_000 });
    await locate(terminal, "findings (1):").expect();
  });
  await step("declining consent writes nothing", () => terminal.write("n"), async () => {
    await locate(terminal, "herdr-app.mod").expect({ timeout: 15_000 });
    assertStateUnchanged(journey, baseline);
    assert.doesNotMatch(readOptional(configPath) ?? "", /toggle-grid/);
  });
  await step("space again reopens the toggle", () => terminal.write(" "), async () => {
    await locate(terminal, "toggle global").unique().expect({ timeout: 10_000 });
  });
  await step("consent reopens", () => terminal.write("g"), async () => {
    await locate(terminal, "1 security finding").expect({ timeout: 30_000 });
  });
  await step("esc cancellation writes nothing", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "herdr-app.mod").expect({ timeout: 15_000 });
    assertStateUnchanged(journey, baseline);
  });
  await step("corrupt archive is refused without writes", async () => {
    fixture.setMarketplaceAdapterArchiveCorruption?.(true);
    await terminal.write(" ");
    await locate(terminal, "toggle global").unique().expect({ timeout: 10_000 });
    await terminal.write("g");
  }, async () => {
    try {
      await locate(terminal, "Marketplace install failed").expect({ timeout: 30_000 });
    } finally {
      fixture.setMarketplaceAdapterArchiveCorruption?.(false);
    }
    assertStateUnchanged(journey, baseline);
  });
  await step("space again reopens the toggle", () => terminal.write(" "), async () => {
    await locate(terminal, "toggle global").unique().expect({ timeout: 10_000 });
  });
  await step("accept the selection", () => terminal.write("g"), async () => {
    await locate(terminal, "1 security finding").expect({ timeout: 30_000 });
  });
  await step("accept consent installs the exact lock coordinate", () => terminal.write("y"), async () => {
    await locate(terminal, "selected adapter resource").expect({ timeout: 30_000 });
    const config = fs.readFileSync(configPath, "utf8");
    assert.match(config, /toggle-grid/, "user config must include the adapter resource selection");
    const lock = fs.readFileSync(lockPath, "utf8");
    assert.match(lock, /kind: herdr-app\/mod/, "lock must record the scoped kind");
    assert.match(lock, /name: toggle-grid/, "lock must record the resource name");
    assert.match(lock, new RegExp(`revision: ${adapterDoc.package_revision}`), "lock must pin the discovery revision");
    assert.match(lock, new RegExp(`registry_id: ${adapterDoc.registry_id}`), "lock must record the immutable registry ID");
    assert.match(lock, new RegExp(`registry_name: ${adapterDoc.registry_slug}`), "lock must record the registry slug");
    assertNoAdapterTrustOrEnable(journey);
  });
  await step("palette offers the adapter toggle on the eligible row", async () => {
    await terminal.write(":");
    await locate(terminal, "Command palette").expect({ timeout: 10_000 });
    await terminal.write("adapter");
    await locate(terminal, "Toggle adapter resource").expect();
    await terminal.write("\r");
  }, async () => {
    await locate(terminal, "toggle global").unique().expect({ timeout: 10_000 });
    await terminal.write("\x1b");
    await locate(terminal, "toggle global").expect({ not: true });
  });
  await step("v opens View settings", () => terminal.write("v"), async () => {
    await locate(terminal, "View settings").unique().expect({ timeout: 10_000 });
  });
  await step("group by Kind keeps the Adapters section pinned", () => terminal.write("ll"), async () => {
    await locate(terminal, "Adapters").expect({ timeout: 10_000 });
    await locate(terminal, "herdr-app").expect();
  });
  await step("then by Source applied keeps the Adapters section pinned", async () => {
    await terminal.write("j");
    await terminal.write("l");
    await terminal.write("\r");
  }, async () => {
    await locate(terminal, "View settings").expect({ not: true });
    await locate(terminal, "Adapters").expect();
    await locate(terminal, "herdr-app").expect();
  });
  await step("space toggles the installed adapter resource off", () => terminal.write(" "), async () => {
    await locate(terminal, "toggle global").unique().expect({ timeout: 10_000 });
  });
  await step("confirm removal", () => terminal.write("g"), async () => {
    // Deselecting lifts discovery suppression; the row returns as available.
    await locate(terminal, "available via Marketplace").expect({ timeout: 30_000 });
    const config = readOptional(configPath) ?? "";
    assert.doesNotMatch(config, /toggle-grid/, "removal must drop the user selection");
    const lock = readOptional(lockPath) ?? "";
    assert.doesNotMatch(lock, /kind: herdr-app\/mod/, "removal must drop the scoped resource lock record");
    assert.doesNotMatch(lock, /name: toggle-grid/, "removal must drop the resource lock name");
  });
  await step("clear the search", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "1 match · esc clear").expect({ not: true });
  });
  await step("search the adapter profile", () => terminal.write("/"), async () => {
    await expectSearchOpen(terminal);
  });
  await step("search the adapter", () => terminal.write("herdr-app"), async () => {
    await locate(terminal, "herdr-app").expect({ timeout: 10_000 });
  });
  await step("apply the search", () => terminal.write("\r"), async () => {
    await locate(terminal, /herdr-app\.mod|adapter\b/).expect();
  });
  await step("space on the adapter profile row is guarded", () => terminal.write(" "), async () => {
    await locate(terminal, "manage adapters with agent-marketplace adapter").expect();
    await locate(terminal, "Toggle all in").expect({ not: true });
    await locate(terminal, "toggle global").expect({ not: true });
  });
  await step("open help", () => terminal.write("?"), async () => {
    await locate(terminal, "Keyboard Shortcuts").expect();
  });
  await step("scroll to the adapters help section", () => terminal.write("\x04\x04\x04\x04\x04\x04"), async () => {
    await locate(terminal, "Adapters:").expect();
  });
  await step("close help", () => terminal.write("?"), async () => {
    await locate(terminal, "Keyboard Shortcuts").expect({ not: true });
    await locate(terminal, "~ in sync").unique().expect({ timeout: 10_000 });
  });
  await step("quit", () => terminal.write("q"), async () => {
    await waitForExit(terminal);
  });
});
