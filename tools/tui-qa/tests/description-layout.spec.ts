import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { after, before } from "node:test";

import { defineFixture, locate, step, waitForExit } from "./helpers.js";

const journey = defineFixture("description-layout", ["tui"], 80, 24, { directorySource: true });
before(async () => {
  await journey.setup();
  for (const [name, description] of [
    ["zz-release-long-fixture-skill", "Compact description"],
    ["y-notification", `${"description ".repeat(37)}FINAL-DESCRIPTION`]
  ]) {
    const directory = path.join(journey.current().registryURL, "skills", name);
    fs.mkdirSync(directory, { recursive: true });
    fs.writeFileSync(path.join(directory, "SKILL.md"), `---\nname: ${name}\ndescription: ${description}\n---\n\nFixture body.\n`);
  }
});
after(journey.cleanup);

// spec: tui-rendering/stacked-summary-lists-only-kind-name-and-status
// spec: tui-rendering/live-notifications-do-not-cover-detail-pane-content
journey.test("stacked fallback hints and notification-height descriptions stay visible", async (terminal) => {
  await locate(terminal, "~ in sync").unique().expect();
  await step("select the long resource name", () => terminal.write("G"), async () => {
    await locate(terminal, /Name:\s+zz-release-long-fixture-skill/).expect();
  });
  await step("stack its summary", () => terminal.write("d"), async () => {
    await locate(terminal, "enter - Full View").expect();
  });
  await step("narrow fallback hint stays inside the visible summary", () => terminal.resize(50, 12), async () => {
    await locate(terminal, "Compact description").expect();
    await locate(terminal, "enter = full view").expect();
    await locate(terminal, "q quit").expect();
  });
  await step("widen the summary", () => terminal.resize(80, 24), async () => {
    await locate(terminal, "enter - Full View").expect();
  });
  await step("select a description that fills the lower summary", () => terminal.write("k"), async () => {
    await locate(terminal, /Name:\s+y-notification/).expect();
    await locate(terminal, "FINAL-DESCRIPTION").expect();
  });
  for (let count = 1; count <= 3; count++) {
    await step(`notification ${count} leaves the description intact`, () => terminal.write("s"), async () => {
      await locate(terminal, "already in sync").nth(count - 1).expect();
      await locate(terminal, "FINAL-DESCRIPTION").expect();
      await locate(terminal, "q quit").expect();
    });
  }
  await step("quit", () => terminal.write("q"), async () => {
    assert.equal((await waitForExit(terminal)).exitCode, 0);
  });
});
