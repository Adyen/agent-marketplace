import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { after, before } from "node:test";

import { defineFixture, locate, step, waitForExit } from "./helpers.js";

const journey = defineFixture("view-preferences-save", ["tui"], 80, 24, { directorySource: true });
before(journey.setup);
after(journey.cleanup);

// spec: tui-startup/confirmed-preference-saves-handle-unreadable-and-invalid-files
journey.test("unreadable preferences stay untouched and malformed repairs keep confirmed settings", async (terminal) => {
  const prefsPath = path.join(journey.current().stateDir, "tui.json");
  const saved = (): unknown => JSON.parse(fs.readFileSync(prefsPath, "utf8"));
  await locate(terminal, "~ in sync").unique().expect();
  await step("select a resource", () => terminal.write("j"), async () => {
    await locate(terminal, /Name:\s+alpha-skill/).expect();
  });
  await step("save stacked layout", () => terminal.write("d"), async () => {
    await locate(terminal, "enter - Full View").expect();
  });
  await step("open grouping", () => terminal.write("v"), async () => {
    await locate(terminal, /▸ Group by:\s+\[Status\]/).expect();
  });
  await step("preview Source", () => terminal.write("l"), async () => {
    await locate(terminal, /▸ Group by:.*\[Source\]/).expect();
  });
  await step("confirm Source", () => terminal.write("\r"), async () => {
    await locate(terminal, "View settings").expect({ not: true });
  });
  assert.deepEqual(saved(), { version: 1, view: { groupBy: "source", thenBy: "none" }, descriptionLayout: "stacked" });
  const original = fs.readFileSync(prefsPath);
  const unchanged = (): void => {
    assert.throws(() => fs.readFileSync(prefsPath), { code: "EACCES" }, "save replaced the unreadable file");
    fs.chmodSync(prefsPath, 0o600);
    assert.deepEqual(fs.readFileSync(prefsPath), original);
    assert.deepEqual(fs.readdirSync(path.dirname(prefsPath)).filter((name) => name.startsWith(".tui-")), []);
    fs.chmodSync(prefsPath, 0);
  };
  fs.chmodSync(prefsPath, 0);
  try {
    await step("layout changes for this session with a save warning", () => terminal.write("d"), async () => {
      await locate(terminal, "view preferences not saved").expect();
      await locate(terminal, "enter - Full View").expect({ not: true });
      await locate(terminal, /Name:\s+alpha-skill/).expect();
    });
    unchanged();
    await step("open grouping while preferences are unreadable", () => terminal.write("v"), async () => {
      await locate(terminal, /▸ Group by:.*\[Source\]/).expect();
    });
    await step("preview Kind", () => terminal.write("l"), async () => {
      await locate(terminal, /▸ Group by:.*\[Kind\]/).expect();
    });
    await step("confirm Kind for this session with a second save warning", () => terminal.write("\r"), async () => {
      await locate(terminal, "View settings").expect({ not: true });
      await locate(terminal, "view preferences not saved").nth(1).expect();
    });
    unchanged();
  } finally {
    fs.chmodSync(prefsPath, 0o600);
  }
  fs.writeFileSync(prefsPath, "{broken");
  await step("repair malformed preferences with the confirmed Kind grouping", () => terminal.write("d"), async () => {
    await locate(terminal, "enter - Full View").expect();
  });
  assert.deepEqual(saved(), { version: 1, view: { groupBy: "kind", thenBy: "none" }, descriptionLayout: "stacked" });
  fs.writeFileSync(prefsPath, "{broken");
  await step("open grouping again", () => terminal.write("v"), async () => {
    await locate(terminal, /▸ Group by:.*\[Kind\]/).expect();
  });
  await step("preview Status", () => terminal.write("l"), async () => {
    await locate(terminal, /▸ Group by:\s+\[Status\]/).expect();
  });
  await step("repair malformed preferences without losing stacked layout", () => terminal.write("\r"), async () => {
    await locate(terminal, "View settings").expect({ not: true });
    await locate(terminal, "enter - Full View").expect();
  });
  assert.deepEqual(saved(), { version: 1, view: { groupBy: "status", thenBy: "none" }, descriptionLayout: "stacked" });
  await step("quit", () => terminal.write("q"), async () => {
    assert.equal((await waitForExit(terminal)).exitCode, 0);
  });
});
